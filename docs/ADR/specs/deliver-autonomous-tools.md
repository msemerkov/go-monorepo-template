# Offline tools in the Deliver Go sandbox — NO_TICKET

## Goal
Enable the operator to run all 30 project checks through the installed Deliver Go isolation boundary on macOS arm64, including a real frozen pnpm installation, without credentials or network access in project jobs.

## Context
[Approved interface and ordered commands](deliver-autonomous-tools-contract.md). On main at cc5aaaab8e5970acbcdf27addfa3e97fea2bca09 the prepared test fails before Vitest because pnpm is unavailable. The launcher filters host paths and accepts specific offline bundles. The prior interactive runner and its 30 passing results cannot be used as evidence for this interface.

## Behaviour
- B1 WHEN generating the project plan THE SYSTEM SHALL emit exactly the 30 unique required IDs in the order and with the commands in the approved interface. Use one local_checks array. Reject missing, reordered, duplicate, optional or unknown entries and unexpected arguments.
- B2 WHEN preparing inputs THE SYSTEM SHALL record tool versions, SHA-256 digests, relevant manifests and lockfiles, verified base and history, scanner freshness limits and fixed command mappings in private versioned metadata. Exclude credentials, host caches, prior build outputs and coordinator state. Reproduce the inputs from documented trusted sources.
- B3 WHEN installing an extension THE SYSTEM SHALL verify the existing installation and staged changes, restrict permissions to the operator, preserve a backup and provide a tested rollback. Refuse concurrent drift, invalid paths or unsafe links. Verify compatibility with existing bundle interfaces and isolation probes before accepting the installation.
- B4 WHEN starting a check THE SYSTEM SHALL validate the installed launcher digest, role, ID and input bindings and verify private copies before executing project code. Reject modified archives, traversal, links escaping extraction, stale Git inputs, lockfile changes and expired scanner databases. Never interpret repository data as host commands.
- B5 WHEN dispatching project commands THE SYSTEM SHALL use the installed isolate interface on a fresh filtered snapshot per job with bounded resources, private temporary storage and no host home, credentials, Docker socket or external networking. Negative probes must demonstrate denial of a host canary, host sockets and external access without contacting external services.
- B6 WHEN executing any frontend job THE SYSTEM SHALL start with empty node_modules and run pnpm install --offline --frozen-lockfile with pinned Node, pnpm and verified store. Run the respective frontend script only on success. A missing package or changed lockfile must fail without downloading or rewriting the lockfile.
- B7 WHEN executing template, lint, security or Go jobs THE SYSTEM SHALL run their actual root Make targets with pinned tools, offline dependencies, verified checksums, necessary Git history and fresh scanner data. Preserve required test infrastructure, shuffle and race detection. Fail on missing dependencies or skipped mandatory tests.
- B8 WHEN a job requires Docker THE SYSTEM SHALL create a disposable guest without an external network interface, verify daemon readiness and load verified images. Provision infra for go-test and go-cover and up for e2e independently. Verify service readiness and execute make down-v inside each guest stack before destruction.
- B9 WHEN executing mobile checks THE SYSTEM SHALL supply pinned offline Flutter, Dart, Android SDK, JDK, Gradle and dependency inputs and execute all four mobile targets including platform generation and real release APK inspection.
- B10 WHEN a job ends, times out or is cancelled THE SYSTEM SHALL propagate failure, stop its processes, tear down its guest and temporary data, and record the check ID, input identity, duration, exit and cleanup outcome without secrets. Reject incomplete cleanup and prevent reuse of abandoned state.
- B11 WHEN test succeeds THE SYSTEM SHALL export fresh JUnit to the designated DELIVER_TEST_REPORT path under the current flow, revision and attempt. Reject unsafe destinations, stale or malformed reports, duplicate IDs, empty, skipped or failed results. Only test may export. Preserve the frontend suite in both profiles.
- B12 WHEN verifying the interactive candidate THE SYSTEM SHALL run all 30 checks through the installed sandbox via the trusted private adapter, check.py ID. Include adapter build, regression tests and branch-inclusive Python coverage of at least 95 percent in build, test and coverage. Include both suites in one JUnit report. Require one current snapshot, verified cleanup, a current requirements matrix and independent code and correctness reviews.
- B13 WHEN repeating setup after GREEN and review THE SYSTEM SHALL verify clean main against GitHub and prepare a private rolling patch/light/code-first profile limited to frontend/src/views/StatusPage.tsx and frontend/src/views/StatusPage.test.tsx. Require one slot, the verified operator as sole trusted labeler, eight-hour expiry, all 15 required PR jobs and one absolute launcher prefix with isolate, correct role and current digest per command.
- B14 WHEN verifying the prepared profile THE SYSTEM SHALL execute all 30 exact wrapped commands in order on a disposable secret-free copy of that same base with fresh frontend JUnit and independently recorded results. Require 30 successes, stable inputs and confirmed cleanup. Reverify any regenerated plan. Report the first failing stage and withhold activation on incompatibility or missing evidence.

## Unchanged
- U1 WHILE supporting this repository THE SYSTEM SHALL CONTINUE TO enforce existing CI checks, coverage floors, Git gates, isolation policy, worker and reviewer boundaries, grant verification and unrelated profiles without a direct host fallback.
- U2 WHILE performing setup THE SYSTEM SHALL CONTINUE TO reserve authorization and publication decisions for the operator. Preserve main, other worktrees, credentials, grants and queue state. Distinguish offline probes from live model readiness.

## Code impact
- scripts/deliver-go-offline/check.py — private coordinator entry point, evidence and validation.
- scripts/deliver-go-offline/plan.py — ordered mapping and profile verification.
- scripts/deliver-go-offline/bundles.py — packaging, integrity and installation with rollback.
- scripts/deliver-go-offline/guest.py — isolated guest inputs, execution and cleanup.
- scripts/deliver-go-offline/launcher.patch — reviewable changes to the installed setup utility if required.
- scripts/deliver-go-offline/tests/test_offline.py — positive and negative regression tests including test_missing_pnpm and report validation.
- README.md, DESIGN.md and SECURITY.md — setup, compatibility, trust boundaries, failure handling and rollback.
- docs/ADR/specs/deliver-autonomous-tools-contract.md and docs/ADR/specs/deliver-autonomous-tools.md — interface and acceptance criteria.

## Non-goals
- Changing the Deliver engine or relaxing sandbox permissions would invalidate verification of the installed boundary.
- Publishing bundles or storing SDKs in Git would expose machine-specific inputs. Keep verified assets private.
- Issuing grants, running live models, claiming tasks and publishing during setup are outside the operator's setup request.

## Decisions
| Date | Decision | Alternatives | Why they lost |
|---|---|---|---|
| 2026-12-29 | Use contract-first and code-first | Patch the host PATH | The installed launcher clears the environment and owns a new offline interface. |
| 2026-12-29 | Verify frozen installs and run Docker in isolated guests | Copy node_modules or share the host socket | Neither verifies a clean install or preserves the host boundary. |
| 2026-12-29 | Verify the generated profile separately | Reuse interactive evidence | The autonomous plan runs on clean main without the interactive adapter. |

## Open questions
None. Availability of the complete toolchain and resource capacity must be demonstrated by actual runs.
