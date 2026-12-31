# Deliver Go offline project checks

## Boundary and inputs

The installed deliver-go-setup owns snapshot isolation. Its prepare command receives an ordered local_checks array of required {id, argv, required} objects and adds exactly one prefix to each argv: absolute installed utility path, isolate, role (test for test, check otherwise), utility SHA-256. Keep setup, grant verification, credential handling, worker and reviewer isolation, and unrelated bundle interfaces compatible. Do not edit the Deliver engine.

Provide reviewed, versioned offline inputs for this repository. Bind every job to its check ID, tool and bundle digests, relevant manifests and lockfiles, and verified Git base where needed. Select a fixed command from trusted configuration. Reject unknown operations, stale or substituted inputs, unsafe paths and links, expired scanner data, or mismatched roles before project execution. Verify the private copies actually used. Do not include credentials, host caches, prior build outputs, private Deliver state or unreviewed host scripts. Keep installation outside Git with restricted permissions, backup, rollback and checks against concurrent changes. Document reproducible packaging in scripts/deliver-go-offline and the project docs.

Every command runs on a fresh isolated snapshot. Provide tools within the boundary, without granting project code host network, Docker socket, host home or coordinator access. Use a disposable networkless guest for Docker-dependent checks, with only guest-local services. Preserve existing sandbox restrictions. No host fallback or synthetic results. Bound runtime and resources. Tear down guests, mounts and temporary data on success, failure and cancellation. Treat incomplete cleanup as failure.

## Ordered project interface

Use root make targets with these IDs unless specified otherwise:

1. init-test, go-lint, proto-lint, proto-breaking, migrations-lint, vuln-check, npm-vuln-check, pub-vuln-check, secrets-scan, actions-lint, docker-lint, renovate-check, thresholds-check.
2. infra, go-test, go-cover, go-build. Recreate infra and verify dependencies for each dependent job.
3. In frontend: install, lint, typecheck, format-check, test, coverage, build. Run pnpm install --offline --frozen-lockfile from empty node_modules for install and before each other job. Use the pinned Node and pnpm versions. Run the corresponding pnpm scripts lint, typecheck, format:check, test, test:coverage and build. Enable default and JUnit reporters for test.
4. mobile-lint, mobile-cover, mobile-platforms-test, mobile-release-check, up, e2e. Include the Flutter, Android and Gradle inputs for real platform generation and APK validation. Recreate up for e2e. Run make down-v inside each disposable stack before guest destruction.

Preserve repository thresholds, Go checksum verification, race, shuffle, full required suites, Git history for gate checks and CI requirements. Record exit, check ID, input identity, duration and cleanup without exposing secrets. Propagate failures. Only test exports fresh JUnit via DELIVER_TEST_REPORT under .agents/deliver/checks/<flow>/<revision>/<attempt>/test.report. Reject missing, stale, malformed, empty, skipped, duplicate or failed results.

## Acceptance and authority

The interactive profile uses a reviewed private check.py ID adapter to invoke the installed isolate interface on the candidate. Include adapter regression tests, coverage and build validation in this flow and preserve both test suites in its JUnit report. Require a current 30/30 Deliver GREEN, negative isolation probes, traceability and independent code and correctness reviews. Earlier interactive results cannot count.

Separately repeat deliver-go setup on clean main. Keep the patch/light/code-first scope restricted to frontend/src/views/StatusPage.tsx and frontend/src/views/StatusPage.test.tsx. Validate the generated plan, all 15 required PR jobs and launcher digests. Execute all 30 exact wrapped project commands in order on a disposable secret-free copy of that same base, including fresh frontend JUnit export. Require zero failures and confirmed cleanup. Reverify any regenerated plan before reporting success. Report any incompatibility and withhold activation on failure. No grant changes, live model calls, queue operations, publication or merge as part of setup.
