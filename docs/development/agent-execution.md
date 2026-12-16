# Agent execution and handoff

## Resume from evidence

Follow [start or resume](../../AGENTS.md#start-or-resume). After compaction or
handoff recover the mandate, domain, visible executor, design, source, evidence
and next action. Follow the [Route restart and map rules](../../AGENTS.md#route-migration).
Verify parent and child issues, including relevant earlier comments. The most
recent comment and GitHub assignees alone cannot establish the current selection.
Record the exact source and evidence at each checkpoint.

## Current selection takes precedence

The latest direct Product Owner instruction and selected GitHub ledger
govern admission. Verify [#497](https://github.com/dianabuilds/ardents-network/issues/497)
and the active child against the [C0 WIP policy](../../AGENTS.md#c0-work-in-progress-limit).
Only explicit selection starts or resumes another domain. A completed predecessor,
idle thread, document cleanup or historical assignment cannot select new work,
research, branches, worktrees or threads.

## Delegated C0 cycle

The [Product Owner mandate](https://github.com/dianabuilds/ardents-network/issues/497#issuecomment-7782104132)
delegates explicit selection to the coordinator (the orchestrator), one open
C0 issue at a time within the WIP limits. A later stop or narrower instruction
takes effect at any step. Pause work outside it, preserve the checkpoint and
record what permits resumption. These role assignments take precedence over
the general transition below. Self-review cannot replace independent review.

At each handoff or state change the coordinator updates one status comment
in #497 with the mandate, selected issue, observable result, roles and visible
thread titles, branch, base and candidate SHAs when known, stage and **one next
action with its owner**. Link evidence in the owning issue. Keep local paths
and internal IDs only in the [private handoff](#transfer-to-a-fresh-agent-session).

On restart reconcile both issues with live threads, operations, worktrees,
diffs and remote refs. Resume the recorded step with the same owners without
duplicating live work. If already integrated, proceed to reconciliation.
On a blocker or conflicting evidence the coordinator preserves the work,
records the exact cause and condition for resumption and resolves the conflict
before proceeding.

1. **Select.** The coordinator checks the open milestone against actual
   remote `dev` behavior, prerequisites and remaining evidence. Exclude deferred
   directions, their children and work depending on them until the Product
   Owner restores scope. Prioritize reproducible obstacles from cold start
   through two-way exchange, recovery and cleanup. Record why this result is
   next and how to falsify it. For a nontrivial choice compare mechanisms in
   analogous systems using dated, versioned primary sources. Record relevant
   differences and a measurable Ardents test. Follow the
   [research workflow](../research/README.md#workflow) and
   [design handoff](documentation.md#research-to-implementation-handoff)
   before dependent implementation.
2. **Prepare.** For each new assignment the coordinator opens a new visible
   implementer thread. The implementer returns the verified, published
   candidate, base, SHA, tree, diff, checks, failures, limits and resources.
   When the first candidate is ready the coordinator opens a separate new
   visible thread for an independent reviewer. Keep the same threads and
   roles through restarts, corrections and changes of base or candidate
   within this assignment.
3. **Review and integrate.** The reviewer inspects the change read-only.
   The same implementer fixes concrete review findings and returns the
   reverified candidate to the same reviewer. Only that reviewer may
   integrate the reviewed SHA into `dev` after the
   [required gates](../../AGENTS.md#verify-and-deliver) pass. Recheck both
   remote refs immediately before integration. If the base or candidate
   changes, return to preparation and repeat review and gates. Confirm and
   report the remote revision and tree to the coordinator.
4. **Reconcile.** The coordinator independently verifies remote `dev` and
   the integrated result, checks that GitHub retains the evidence and
   remaining obligations, and accounts for processes, leases and artifacts.
   Confirm original operations ended, leases were released and required
   artifacts are retained outside the checkout. Inspect staged,
   unstaged, untracked and ignored files. Remove only this assignment's clean,
   fully merged worktree and branches without force. Preserve shared, foreign
   or uncertain resources. Resolve discrepancies and record the outcome in
   #497 before the next selection.

## Delegated project-wide domain transition

The Product Owner delegated the entire DDD transition on 2026-10-04. The
orchestrator remains responsible through delivery of every maintained scenario.
Continue routine slices within the selected scope across turns, compactions
and issue boundaries without repeating permission. Apply this cycle to each
authorized domain.

1. **Verify the design.** Inspect current contracts, code and real consumers.
   Define the question, language, rules, aggregates where appropriate, distinct
   consistency owners, state, resources, termination, exclusions and dependencies.
   Recover misplaced rules in both directions. Separate technical mechanisms
   from authority. Capture defects, independent behavioral oracles, durable and
   byte compatibility, regression scope and release criteria. Record each
   cross-domain operation using the [interaction contract](domain-map.md#inter-domain-interaction-contract)
   and [interface checklist](domain-map.md#interface-checklist-for-development-plans).
   Both neighbors retain authority, effects and physical completion obligations.
2. **Assign within selection.** Follow the [C0 cycle](#delegated-c0-cycle)
   for new assignments under that mandate. Within one assignment continue
   the authorized visible thread, checkout and implementation owner across
   sequential dependencies. Record the active issue in C0. Give the executor
   the design, source identity, consumers, profiles and criteria through
   full regression and delivery to `dev`.
3. **Implement and repair.** The executor owns code, tests, diagnosis and
   authorized Git work. The orchestrator owns design, review of completed
   results and map reconciliation. When the Product Owner delegates framing,
   self-review and reconciliation to the executor, label the self-review and
   proceed without waiting for an inactive orchestrator.
4. **Verify the complete change.** Exercise genuine new authority, durable
   owners and real product consumers across affected domains. Cover success,
   causal refusals, concurrency, persistence, joined termination and both
   selected Carriers where applicable. Run the [full gate](testing.md#ordinary-checks)
   on the exact integration candidate. A source move, old-runtime bridge,
   substitute neighbor or result on a previous revision cannot prove integration.
5. **Deliver and verify.** Update current owners and commit each coherent
   verified change separately. Within this delegation the Product Owner already
   authorized commits, pushes, merges into `dev` and publication of tasks and
   results in GitHub. Keep hooks and gates enabled. Merge separate branches
   into `dev`, push and confirm the integrated tree and remote revision.
   Reconcile the full domain map and return defects to their executor.
6. **Prepare the next boundary.** After release and integration record the
   dependency-ready plan and acceptance criteria in GitHub. Preparation grants
   no automatic implementation assignment.

## Ownership and evidence rules

- Keep the domain goal, decisions, progress, source and evidence visible in
  the assigned thread. Authorized internal subtasks require an explicit result
  and disjoint file and lifecycle ownership. Never take over another owner's
  implementation or index. Send deviations to that owner with location, contract
  and bounded correction. Unattended automation and monitoring require authorization.
- Use #497's transition conditions. Verify committed prerequisite components
  and source-matched evidence. Record early components in the owning issue and
  dependency map within the selected WIP. Preserve predecessor acceptance
  obligations. Distinguish component readiness, issue acceptance, integration
  and installed qualification.
- For each invariant record rule, owner, real consumer, effect or commit point,
  positive and causal refusal cases, source identity and result. Distinguish
  reported results, inspected receipts and independently reproduced evidence.
  Keep claims within the exercised boundary.

## Active implementation slices

Follow [execution, design and review](../../AGENTS.md#execution-design-and-review).
Keep one observable next result. Resolve routine choices from current owners.
Repair defects, tool and environment failures before adding features. Continue
authorized work after a slice, failed attempt or lost summary. Poll live handles
or authoritative state after an observation timeout. Cancel and join physical
operations when required. Engineering retries grant no protocol retries, refunds,
redraws, deadline extensions or weaker bounds.

## Validate and retain a coherent result

Reproduce failures at the actual owner. State any fixture limits on scheduling
or qualification. Fixtures cannot supply missing product mechanisms. Run quick
checks while coding and repeat affected checks after a fix. Retain failed
attempts and source identities. Expand passing checks only for a concrete reason.
Close issues only after all acceptance and integration obligations are met.
Keep missing prerequisites, incomplete consumers and deadcode failures visible.

## Progress communication

At a meaningful change, report the same concise state in the active conversation
and the owning GitHub record, within the user's authorized publication scope:

- active issue and acceptance criterion;
- criterion completed, evidence identity and coverage limits;
- criterion remaining or exact blocker;
- next observable result.

Use distinct states: in progress, verified locally, awaiting integration, and
accepted/integrated. Do not use an invented completion percentage or count code
changes as a delivered user journey. Keep the parent plan consistent with the
active child assigned to that implementer.

Do not publish raw captures, local secrets or sensitive operational details.
If automatic approval review rejects a write, report the exact action and
reason, preserve the prepared payload, and follow the review's allowed safer
alternative or obtain the necessary authorization. Do not bypass a rejection
through another tool or endpoint.

## Transfer to a fresh agent session

Run `python3 scripts/dev.py context --handoff` to print a starting template.
Fill in the facts Git cannot supply, especially the decision behind the last
change and the next failing command. Keep the output private and review it
before sharing. Finish or explicitly transfer each live tool/process handle.
Save the completed handoff outside the repository. Include the worktree,
checkpoint and evidence paths, exact next defect or test, selected model,
suggested skills and unresolved approval boundaries. Link to the owning
issues and documents.

Only the receiving session implements after handoff. The outgoing session may
coordinate and verify status, but must not edit concurrently. Transfer does not
complete the parent goal or authorize closing its issues.
