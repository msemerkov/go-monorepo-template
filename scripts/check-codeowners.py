"""Prove protected glob coverage without relying on currently tracked paths."""

import json
import re
import sys
from fnmatch import fnmatchcase
from pathlib import Path

SETTINGS = Path(".claude/settings.json")
OWNERS = Path(".github/CODEOWNERS")
HANDLE = re.compile(
    r"@(?=[a-zA-Z0-9-]{1,39}(?:/|$))[a-zA-Z0-9]+(?:-[a-zA-Z0-9]+)*"
    r"(?:/[a-zA-Z0-9]+(?:[-_][a-zA-Z0-9]+)*)?"
)


def read(path):
    if path.is_symlink() or path.parent.is_symlink() or not path.is_file():
        raise ValueError(f"{path}: expected a regular file")
    if path == OWNERS and path.stat().st_size >= 3_000_000:
        raise ValueError(f"{OWNERS}: file must be smaller than 3 MB")
    try:
        return path.read_text(encoding="utf-8")
    except UnicodeError as error:
        raise ValueError(f"{path}: {error}") from error


def pattern(raw, source, github=False):
    rooted = raw.startswith("/")
    parts = raw[int(rooted):].split("/")
    if github and parts[-1] == "":
        parts[-1] = "**"
    if github and not rooted and "/" not in raw.rstrip("/"):
        parts.insert(0, "**")
    recursive = parts[0] == "**"
    subtree = parts[-1] == "**"
    names = parts[int(recursive):len(parts) - int(subtree)]
    if not names or any(
        name in (".", "..") or "**" in name or not re.fullmatch(r"[a-zA-Z0-9_.*-]+", name)
        for name in names
    ):
        raise ValueError(f"{source}: unsupported pattern {raw!r}")
    return recursive, names, subtree


def unique_keys(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(f"duplicate key {key!r}")
        result[key] = value
    return result


def invalid_constant(value):
    raise ValueError(f"invalid JSON constant {value}")


def protected():
    data = read(SETTINGS)
    try:
        settings = json.loads(data, object_pairs_hook=unique_keys, parse_constant=invalid_constant)
        ask = settings["permissions"]["ask"]
    except (KeyError, TypeError, ValueError) as error:
        raise ValueError(f"{SETTINGS}: invalid permissions.ask: {error}") from error
    if not isinstance(ask, list) or not ask:
        raise ValueError(f"{SETTINGS}: expected nonempty permissions.ask")
    for rule in ask:
        if not isinstance(rule, str) or not re.fullmatch(r"Edit\(/[^()]+\)", rule):
            raise ValueError(f"{SETTINGS}: unsupported permissions.ask rule {rule!r}")
        yield rule, pattern(rule[5:-1], SETTINGS)
    yield str(OWNERS), pattern("/" + str(OWNERS), OWNERS)


def rules():
    data = read(OWNERS)
    for number, line in enumerate(data.split("\n"), 1):
        source = f"{OWNERS}:{number}"
        line = re.sub(r"(^|[ \t])#.*", "", line)
        if re.search(r"[^\t -~]", line):
            raise ValueError(f"{source}: unsupported character")
        fields = line.split()
        if not fields:
            continue
        raw, *owners = fields
        for owner in owners:
            if not HANDLE.fullmatch(owner):
                raise ValueError(f"{source}: invalid owner {owner!r}")
        yield pattern(raw, source, github=True), bool(owners), f"{source} {raw}"


def includes(outer, inner):
    if outer in ("*", inner):
        return True
    if "*" not in inner:
        return fnmatchcase(inner, outer)
    if outer.count("*") == 1:
        prefix, suffix = outer.split("*")
        return inner.startswith(prefix) and inner.endswith(suffix)
    return False


def covers(outer, inner):
    anywhere, names, tree = outer
    nested, target, descendants = inner
    if nested and not anywhere:
        return False
    if tree:
        # A trailing /** requires at least one child.
        limit = len(target) - len(names) + int(descendants)
        offsets = range(limit if anywhere else min(1, limit))
    elif descendants:
        return anywhere and names == ["*"]
    elif anywhere:
        offsets = [len(target) - len(names)] if len(target) >= len(names) else []
    else:
        offsets = [0] if len(target) == len(names) else []
    return any(
        all(includes(name, target[i + j]) for j, name in enumerate(names))
        for i in offsets
    )


def may_clear(clear, target):
    anywhere, names, _ = clear
    nested, paths, tree = target
    # A directory match can also clear descendants. With a recursive
    # prefix the two patterns can occur at different depths.
    if nested:
        return True
    for start in range(len(paths)) if anywhere else [0]:
        if not tree and start + len(names) > len(paths):
            continue
        for left, right in zip(names, paths[start:]):
            if "*" not in left and not fnmatchcase(left, right):
                break
            if "*" not in right and not fnmatchcase(right, left):
                break
        else:
            return True
    return tree and anywhere


def restores(rule, clear):
    # A direct-child wildcard cannot restore a cleared directory's subtree.
    if rule != clear and not rule[2] and rule[1][-1] == "*" and len(rule[1]) > 1:
        return False
    return covers(rule, clear)


def check():
    ordered = list(rules())[::-1]
    for label, target in protected():
        later = []
        for glob, owned, source in ordered:
            if owned:
                if covers(glob, target):
                    break
                later.append(glob)
            elif may_clear(glob, target) and not any(restores(rule, glob) for rule in later):
                raise ValueError(f"{source} may remove ownership of {label}")
        else:
            raise ValueError(f"{OWNERS}: missing coverage for {label} from {SETTINGS}")


if __name__ == "__main__":
    try:
        check()
    except (OSError, ValueError) as error:
        sys.exit(str(error))
