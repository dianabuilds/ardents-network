# Working in Ardents Network

One task, one working thread, one responsible agent. Own design, implementation,
checks, review requests, authorized integration and cleanup.
Keep current status and evidence in the task's GitHub issue. A separate
coordination thread is optional. Keep this file independent of model names,
issue numbers and current assignments.

## Start or resume

1. Read the task and any handoff. In the assigned checkout run
   `python3 scripts/dev.py context`. Add `--issue NUMBER` to read GitHub or
   `--base REF` for a target other than the local `origin/dev` ref.
   Verify the checkout, branch, HEAD, base freshness and actual diffs.
   Preserve the branch, index, unrelated changes and untracked work.
2. Follow [task selection and delivery](docs/development/agent-execution.md).
   Confirm the owner, observable result, missing evidence and limits.
3. Follow the [current-document route](#current-document-route).
   Use `python3 scripts/dev.py domain NAME` to find map entries, package
   registrations, test profiles and importers. Check real callers in source.
4. Run `python3 scripts/dev.py doctor` before build or test commands. Use `python` on
   Windows. See [local setup](CONTRIBUTING.md#local-setup) for tool discovery,
   installation and hooks.

## C0 work-in-progress limit

[GitHub Issues in C0 Closed Alpha](https://github.com/dianabuilds/ardents-network/milestone/1)
is the sole C0 ledger. If unavailable, only clarify contracts, review work
or repair a failing baseline. Follow the latest direct Product Owner instruction.
Only the Product Owner or an explicitly authorized delegate selects work.

- At most two explicitly selected implementation issues may be active across
  the project by default. Record any larger Product Owner authorization,
  its count and selected issues in GitHub before starting additional work.
- One writer per task and one active implementation per owner. Isolate
  concurrent tasks in separate worktrees.
  Never add implementers or branches just for speed. Paused work stays paused
  until selected. A read-only reviewer may inspect one bounded change.
- At most one explicitly selected research question may be active.
  All admission, review, verification and acceptance rules still apply.

## Order of authority

Resolve conflicts in descending order.

1. Accepted ADRs
2. Product contract and threat model
3. Completed research and its evidence
4. Experiments
5. Historical material in `old`

## Current-document route

For maintained C0 work read [scope](docs/product/scope.md), the
[threat model](docs/security/threat-model.md), the affected
[technical owner](docs/README.md#owners) and the relevant
[development owner](docs/development/README.md) before searching broadly.
Read ADRs through those owners or scope. Consult research, experiments, receipts,
compatibility trees and `old` only for named provenance. Never rewrite or delete
`old`. Reuse from it requires explicit justification in current research.

Update the [owning document](docs/development/documentation.md) with each
change. Keep product terms in [CONTEXT.md](CONTEXT.md). Preserve distinct
identities, Credentials and Capabilities. Keep planning labels out of domain
language, packages and runtime contracts. Preserve accepted wire and persisted
identities until an explicit researched migration retires them.

## Execution, design and review

Choose the [review by risk](docs/development/agent-execution.md#choose-the-review-by-risk).
For code, tests, tooling, policy and architectural changes, request a temporary
independent read-only reviewer on the fixed candidate. The task owner handles
corrections and authorized integration. Follow the
[design handoff](docs/development/documentation.md#research-to-implementation-handoff)
for consequential decisions before dependent work.

- **Go changes.** Follow [repository layout](docs/development/repository-layout.md).
  Keep one root module, thin commands and cohesive internal packages. Support
  Windows, Ubuntu and macOS. Isolate native capabilities under `internal/host/`.
  Choose files by responsibility and lifecycle. First-party cgo, `unsafe`,
  implicit `init` and `panic` require a superseding accepted ADR and risk tests.
- **Package changes.** Register additions, renames, exact permitted imports and
  command ownership in the [package map](docs/development/package-map.md).
  Every new package, including a subpackage, needs `doc.go`, implementation,
  behavior tests and a real non-test caller in the same change.
- **Dependencies.** Prefer the standard library. Apply the [dependency register](docs/development/dependencies.md)
  before editing `go.mod` and to transitive dependencies and tools. Fix each
  known finding or provide scoped reproducible evidence of non-applicability.
  Never implement cryptographic primitives.
- **Protection.** Preserve the [common baseline](docs/development/documentation.md#system-protection-workstream).
  Refuse when required protection is absent. State protected information,
  adversary, conditions, measurement and limits for each privacy claim.
  Restrict installed evidence to exercised artifacts and profiles. A walkthrough
  or internal review cannot establish external validation.
- **Research.** Follow the [workflow](docs/research/README.md#workflow).
  Register the question and define falsification criteria before experiments.
  Use the [template](docs/research/template.md), dated primary sources and
  reproducible measurements. Separate facts, assumptions and recommendations.
  Reserve short ADRs for consequential, hard-to-reverse decisions. Technology
  lock-in requires research and an accepted ADR.

## Route migration

Before any Route migration edit and after every compaction or handoff, read the
[entire contract](docs/development/route-migration-contract.md) from disk.
Follow its restart and acceptance rules. New Route connects only to new domains
and new command composition. Forbid old runtime imports, reverse consumers,
delegating wrappers, callback bridges and shared live roots even in tests.
Only a direct Product Owner decision may change that boundary. Preserve its checks.

The task owner rereads the [domain map](docs/development/domain-map.md)
after compaction or handoff and reconciles ownership, boundaries and actual
results after each accepted slice. Retain future domains and verify real consumers.

## Verify and deliver

- Match [local checks](docs/development/testing.md#local-change-selection) to
  the actual change. Check documentation links and examples. For developer
  helpers run their focused tests. Reserve `quick-check` for broader impact
  or an explicit requirement. Missing prerequisites invalidate a run.
- Run `git diff --check` and inspect the staged diff separately.
  Install tools only through explicit `make tools-install`. Keep caches,
  captures, credentials and generated artifacts outside the repository.
- Commit only the verified change. Keep hooks and gates enabled. PR CI must
  cover `make check` and portable checks on the integration candidate. For a
  direct fast-forward, dispatch `quality` on the candidate branch and confirm
  success on its exact SHA before integration, or run `make check` once on
  that candidate. Verify the integrated tree and remote revision. If the tree
  differs, run the gate on the integrated commit.
- [Report outcomes](docs/development/agent-execution.md#reporting-results) and
  [transfer unfinished work](docs/development/agent-execution.md#transfer-to-a-fresh-agent-session)
  without duplicating the issue in another thread.

## Remote development stands

Own each [standctl run](scripts/standctl/README.md) through cleanup. Check
`git status --short --branch` and, for multiple checkouts, `git worktree list --porcelain`.
Run from the assigned checkout or supply `--repo`. Select the correct commit.
For uncommitted changes prepare a scoped external snapshot and inspect its diff
before upload. Standctl archives committed files only.

Use the shared external inventory, required Compose service and standctl
`doctor`. Let it select a free compatible host unless one is required.
Confirm checkout, commit and stand, monitor to completion and verify lease
release. Recover only your own lease. Keep SSH material outside Git.
