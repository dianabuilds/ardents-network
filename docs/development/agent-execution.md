# Task ownership and delivery

Use one working thread per task. One agent owns the result from design through
verification, authorized integration and cleanup. Ask the Product Owner for
decisions outside the mandate. Resolve engineering choices and failures within it.

A project conversation can compare priorities, dependencies and progress on
request. Work continues without it. A provider, model, session or thread title
does not confer ownership. Preserve existing assignments, review requests,
resource limits and narrower instructions when adopting this workflow.

## Current selection takes precedence

Follow [start or resume](../../AGENTS.md#start-or-resume). Check the latest
direct Product Owner instruction, the task issue and relevant earlier decisions.
For C0, verify the milestone and [WIP limit](../../AGENTS.md#c0-work-in-progress-limit).
Check [#497](https://github.com/dianabuilds/ardents-network/issues/497) for
domain order, holds, cross-task decisions and acceptance dependencies. Keep
the current owner, stage and evidence in the task issue alone. A stale parent
summary, an assignee, a free slot or a completed prerequisite cannot start work.

The Product Owner selects work or explicitly delegates selection. Under the
[delegated C0 cycle](https://github.com/dianabuilds/ardents-network/issues/497#issuecomment-7782104132),
select one eligible open issue at a time within that mandate. Verify actual
remote `dev`, prerequisites and missing evidence. Exclude deferred work and
its dependents. Prioritize reproducible obstacles from cold start through
two-way exchange, recovery and cleanup. Record the reason and a falsifiable
outcome. A later stop or narrower instruction takes effect immediately.

Use the assigned checkout. Give parallel tasks separate worktrees, disjoint
writes and separate resource leases. Serialize shared edits and integration.
Verify the active writer, Git state and live operations before resuming.
Resolve conflicting evidence before the affected step. Never take over
another task's index, processes or stand. Unattended automation and monitoring
require authorization.

## Choose the review by risk

Apply the highest applicable row. Reassess the actual diff before delivery.
Explicit review requirements and specialized acceptance rules always apply.

| Change | Preparation | Review |
| --- | --- | --- |
| Editorial or formatting correction to documentation with unchanged meaning | Describe the correction and check the result | Owner may record self-review |
| Code, tests, tooling, policy, workflow or uncertain impact | Identify the contract, observable outcome and failure cases | Independent review |
| Architecture, authority, protocol, privacy, durable compatibility or protection guarantees | Resolve design and evidence before dependent implementation | Independent review of contracts, consumers, failure paths and final change |

All rows retain the [required checks](../../AGENTS.md#verify-and-deliver).
Apply the [design handoff](documentation.md#research-to-implementation-handoff)
before creating delivery tasks. For nontrivial choices compare mechanisms
using dated, versioned primary sources and a measurable Ardents test. Follow
the [research workflow](../research/README.md#workflow) and obtain required
ADRs. If new evidence invalidates a decision, return the affected scope to
design with the contradiction, evidence and proposal.

## Deliver the task

1. **Define the result.** Use the [task template](../../.github/ISSUE_TEMPLATE/task.md)
   or update the existing issue. Identify the owner, scope, exclusions, checks
   and acceptance criteria. Confirm authority for external operations.
2. **Implement and verify.** Reproduce failures at the responsible owner.
   Change code, tests and current documents together. Verify real callers,
   positive and causal refusal cases, cleanup and any applicable profiles.
   Preserve failures, fixture limits and exact source identities. A timeout
   requires checking the original operation. Engineering retries grant no
   protocol retries, refunds, redraws, deadline extensions or weaker bounds.
3. **Review a fixed candidate.** For independent review, request a temporary
   read-only reviewer in a separate context. Supply the issue, contract, base
   and candidate SHAs, diff, checks and gaps. Pause edits during review.
   Obtain findings with locations or explicit approval for that revision.
   The reviewer reports to the task owner and never edits or merges the change.
   The owner fixes findings, reruns checks and requests review of the new
   candidate. If independent review is unavailable, record the blocker and
   keep integration pending. Self-review cannot satisfy this requirement.
4. **Integrate when authorized.** The task owner verifies the review decision
   and passing [gates](../../AGENTS.md#verify-and-deliver), then rechecks both
   remote refs immediately before integration. If the base or candidate
   changed, rebuild the candidate and repeat review and gates. Integrate only
   the verified result and confirm the remote revision and tree. Review
   grants no Git permissions. Without integration authority, retain the
   verified candidate and report what remains.
5. **Finish.** Account for processes, leases and external evidence even on
   failure or interruption. Inspect staged, unstaged, untracked and ignored
   files. Remove only this task's clean, fully merged temporary worktree and
   branches without force. Preserve shared or uncertain resources. Close
   the issue only after all acceptance and integration obligations are met.

## Reporting results

Update the task issue at selection, a consequential decision, a blocker,
review and delivery. Maintain one current status with the next action or
condition for resumption. Link durable evidence and review decisions to exact
revisions. Retain failed attempts and distinguish reported, inspected and
independently reproduced results. Avoid per-command updates and duplicate
progress logs in parent issues. Record shared decisions or WIP exceptions
once in the parent and link them from affected tasks.

Report the outcome, limits and remaining decision concisely to the Product
Owner. Distinguish local verification, pending integration, integration,
issue acceptance and installed qualification. A component pass cannot
establish a complete journey. If GitHub is unavailable, retain the checkpoint
privately and apply the [C0 restrictions](../../AGENTS.md#c0-work-in-progress-limit).

## Transfer to a fresh agent session

Resume from the issue and verified Git state after a restart. For a change of
owner or live work that cannot be recovered from them, use
`python3 scripts/dev.py context --handoff`. Complete only the missing facts
outside the checkout. Stop the outgoing writer and finish or explicitly
transfer live operations. The recipient checks the diff, review, evidence,
permissions and resources before writing. Preserve the scope and next action.

The Product Owner permits coordination between Ardents threads on the same
task. Return review findings directly to the owner or through the issue.
If delivery is unavailable, retain a private handoff. Never require the
Product Owner to relay messages. Share only authorized inputs with an approved
provider. Keep credentials, raw logs, personal paths, conversation history
and session IDs out of GitHub. Respect tool permissions and report denials.
Never retry a denied operation through another provider.

## Delegated project-wide domain transition

The 2026-10-04 delegation continues across sessions within selected scope,
including scoped commits, pushes, integration into `dev` and GitHub reporting
unless narrowed by the Product Owner. The task owner carries the design and
verification duties called orchestration in the
[Route contract](route-migration-contract.md). Preserve its checkout,
sequencing, restart, checkpoint, isolation and acceptance rules.

- Verify current contracts, language, aggregates, consistency boundaries,
  state, resources, termination, exclusions and dependencies. Recover
  misplaced rules in both directions. Check real producers and consumers
  against the [interaction contract](domain-map.md#inter-domain-interaction-contract)
  and [interface checklist](domain-map.md#interface-checklist-for-development-plans).
- For each invariant identify its owner, effect or commit point, independent
  oracle and evidence. Verify wire and durable compatibility, concurrency,
  persistence, causal refusals and joined termination across affected domains
  and both selected Carriers where applicable. Fixtures cannot supply missing
  authority or replace a real consumer.
- [Reconcile the domain map](domain-map.md#updating-after-a-completed-slice)
  with each accepted result. Record remaining dependencies and acceptance
  conditions in GitHub. Preserve predecessor obligations through delivery
  of all maintained scenarios. Planning the next boundary does not select it.
