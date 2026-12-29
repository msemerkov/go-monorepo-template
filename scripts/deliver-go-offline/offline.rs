// Compiled into deliver-go-runner. No project input selects an executable or host path.
use super::*;
use serde_json::Value as V;
use std::ffi::CString;
use std::os::unix::ffi::OsStrExt;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Instant;

const CONFIG: &[u8] = include_bytes!("manifest.json");
static CANCELLED: AtomicBool = AtomicBool::new(false);

extern "C" fn cancel(_: libc::c_int) {
    CANCELLED.store(true, Ordering::SeqCst);
}

fn clone_input(src: &Path, dst: &Path, expected: &V) -> Res<()> {
    require(src.canonicalize()? == src, "indirect input")?;
    let info = src.symlink_metadata()?;
    require(
        info.is_file()
            && info.nlink() == 1
            && info.mode() & 0o077 == 0
            && info.uid() == unsafe { libc::geteuid() },
        "unsafe input",
    )?;
    fs::create_dir_all(dst.parent().ok_or("missing directory")?)?;
    let a = CString::new(src.as_os_str().as_bytes())?;
    let b = CString::new(dst.as_os_str().as_bytes())?;
    if unsafe {
        libc::clonefile(a.as_ptr(), b.as_ptr(), 0x0008 /* CLONE_NOFOLLOW_ANY */)
    } != 0
    {
        copy(src, dst)?;
    }
    let mut digest = Sha256::new();
    let mut file = fs::File::options()
        .read(true)
        .custom_flags(libc::O_NOFOLLOW)
        .open(dst)?;
    require(file.metadata()?.is_file(), "invalid clone")?;
    io::copy(&mut file, &mut digest)?;
    require(
        format!("{:x}", digest.finalize()) == *expected,
        "input changed",
    )
}

fn prepare(root: &Path, config: &V, key: &str, mode: &str) -> Res<()> {
    let source = Path::new(config["inputs"].as_str().ok_or("input root")?);
    let work = root.join("work");
    for (name, value) in config["files"].as_object().ok_or("manifests")? {
        require(
            hash(fs::read(work.join(name))?) == *value,
            "manifest changed",
        )?;
    }
    // Generic Rust checks provision a registry. This profile never needs a host cache.
    for name in ["Cargo.toml", "engine-rs/Cargo.toml"] {
        require(!work.join(name).exists(), "unexpected toolchain request")?;
    }
    if mode == "interactive" {
        for (name, value) in config["adapter"].as_object().ok_or("adapter")? {
            require(
                hash(fs::read(
                    work.join("scripts/deliver-go-offline").join(name),
                )?) == *value,
                "adapter changed",
            )?;
        }
    }
    let base = config["base"].as_str().ok_or("base")?;
    for rev in ["HEAD", "refs/remotes/origin/main^{commit}"] {
        require(git(&["rev-parse", "--verify", rev])? == base, "stale base")?;
    }
    git(&[
        "-c",
        "core.fsmonitor=false",
        "diff",
        "--no-ext-diff",
        "--no-textconv",
        "--exit-code",
        base,
        "--",
        ".claude",
        ".env.example",
    ])?;
    require(
        git(&[
            "ls-files",
            "--others",
            "--exclude-standard",
            "--",
            ".claude",
        ])?
        .is_empty(),
        "untracked gate inputs",
    )?;
    for item in config["jobs"][key][mode].as_array().ok_or("unknown job")? {
        let name = item.as_str().ok_or("input name")?;
        clone_input(
            &source.join(name),
            &root.join(name),
            &config["archives"][name],
        )?;
        require(!CANCELLED.load(Ordering::SeqCst), "cancelled")?;
    }
    fs::write(root.join("manifest.json"), CONFIG)?;
    fs::write(root.join("plan.py"), include_bytes!("plan.py"))?;
    fs::write(root.join("guest.py"), include_bytes!("guest.py"))?;
    Ok(())
}

fn active(started: Instant) -> Res<()> {
    require(
        !CANCELLED.load(Ordering::SeqCst) && started.elapsed() < Duration::from_secs(780),
        "cancelled or timed out",
    )
}

fn shutdown(child: &mut std::process::Child) -> Res<()> {
    let pid = child.id() as libc::pid_t;
    unsafe {
        libc::kill(pid, libc::SIGTERM);
    }
    let started = Instant::now();
    while started.elapsed() < Duration::from_secs(10) {
        if child.try_wait()?.is_some() {
            return Ok(());
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    // Only the guest builder can spawn QEMU. Stop it before enumerating its
    // direct children so it cannot reap them and allow PID reuse.
    unsafe {
        libc::kill(pid, libc::SIGSTOP);
    }
    while started.elapsed() < Duration::from_secs(12) {
        let mut status = 0;
        if unsafe { libc::waitpid(pid, &mut status, libc::WNOHANG | libc::WUNTRACED) } == pid {
            if !libc::WIFSTOPPED(status) {
                return Ok(());
            }
            let mut children = [0i32; 4];
            unsafe {
                libc::proc_listchildpids(
                    pid,
                    children.as_mut_ptr().cast(),
                    std::mem::size_of_val(&children) as i32,
                );
                for id in children {
                    if id > 1 && libc::getpgid(id) == libc::getpgrp() {
                        libc::kill(id, libc::SIGKILL);
                    }
                }
            }
            break;
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    child.kill()?;
    while started.elapsed() < Duration::from_secs(15) && child.try_wait()?.is_none() {
        std::thread::sleep(Duration::from_millis(50));
    }
    Err("guest cleanup unconfirmed".into())
}

fn export(dest: &Path, data: &[u8], started: Instant) -> Res<()> {
    require(report_dest()? == dest, "output changed")?;
    active(started)?;
    let mut file = fs::OpenOptions::new()
        .create_new(true)
        .write(true)
        .mode(0o600)
        .open(dest)?;
    let result = file
        .write_all(data)
        .map_err(Into::into)
        .and_then(|_| active(started));
    if result.is_err() {
        let opened = file.metadata()?;
        let current = dest.symlink_metadata()?;
        require(
            opened.dev() == current.dev() && opened.ino() == current.ino(),
            "output changed",
        )?;
        fs::remove_file(dest)?;
    }
    result
}

pub fn launch_job(role: &str, argv: &[String]) -> Res<()> {
    let [_, identity, key, mode] = argv else {
        return Err("invalid offline request".into());
    };
    let config: V = serde_json::from_slice(CONFIG)?;
    require(
        identity == &hash(CONFIG)
            && matches!(mode.as_str(), "interactive" | "project")
            && role == if key == "test" { "test" } else { "check" }
            && config["jobs"][key][mode].is_array(),
        "invalid job binding",
    )?;
    for sig in [libc::SIGINT, libc::SIGTERM, libc::SIGHUP] {
        unsafe {
            libc::signal(sig, cancel as *const () as libc::sighandler_t);
        }
    }
    let started = Instant::now();
    let tmp = fresh()?;
    let root = &tmp.0;
    let mut reaped = true;
    let result = (|| -> Res<Option<(PathBuf, Vec<u8>)>> {
        let report = if role == "test" {
            Some(report_dest()?)
        } else {
            None
        };
        fs::create_dir(root.join("work"))?;
        snapshot(&root.join("work"))?;
        active(started)?;
        prepare(root, &config, key, mode)?;
        active(started)?;
        let args = [
            "/Library/Developer/CommandLineTools/usr/bin/python3".into(),
            "-ISB".into(),
            root.join("guest.py").to_string_lossy().into_owned(),
            key.clone(),
            mode.clone(),
        ];
        let mut cmd = command(root, role, &args, report.is_some(), false)?;
        active(started)?;
        let mut child = cmd.spawn()?;
        loop {
            match child.try_wait() {
                Ok(Some(status)) => {
                    require(status.success(), "guest failed")?;
                    break;
                }
                Ok(None) if active(started).is_ok() => {
                    std::thread::sleep(Duration::from_millis(100))
                }
                _ => {
                    reaped = shutdown(&mut child).is_ok();
                    return Err("guest interrupted".into());
                }
            }
        }
        active(started)?;
        if let Some(dest) = report {
            let path = root.join("report");
            let info = path.symlink_metadata()?;
            require(
                info.is_file() && info.nlink() == 1 && (1..=16 << 20).contains(&info.len()),
                "invalid report",
            )?;
            return Ok(Some((dest, fs::read(path)?)));
        }
        Ok(None)
    })();
    let cleaned = fs::remove_dir_all(root).is_ok() && reaped;
    let outcome = result.and_then(|report| {
        require(cleaned, "cleanup failed")?;
        active(started)?;
        if let Some((dest, data)) = report {
            export(&dest, &data, started)?;
        }
        active(started)
    });
    println!(
        "{}",
        serde_json::json!({"id": key, "inputs": identity, "mode":mode,
        "duration_ms":started.elapsed().as_millis(), "exit":if outcome.is_ok() {0} else {1},
        "cleanup":cleaned})
    );
    outcome
}
