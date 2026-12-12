---
status: accepted
date: 2026-09-30
---

# ADR-0119 — Authenticate the protected Endpoint generation in the same Release set

## Context

[R-170](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/research/records/r-170-unified-protected-endpoint-artifact.md)
established that enrollment-v3 authenticates declared bytes but has no protected
worker inventory projection. Existing replacement authorization covers only the
executable. Root-installed worker digests establish local integrity, not Release
provenance. The Product Owner accepted the contract on 2026-09-30 and selected a single protected generation format for Ubuntu 22.04, 24.04 and 26.04 on 2026-12-11.

## Decision

1. Distribute one authenticated bundle with one independently delivered initial
   enrollment pin. Retain Network enrollment-v3 and its retired-version refusal.
   No second worker pin or new trust root is introduced. The pin remains
   first-install-only and never authorizes a successor.
2. Add `protected-endpoint.json` as a flat enrollment companion, projected
   outside Release metadata. Authenticate its bytes as target
   `ardents/linux-amd64/protected-endpoint` in the same signed metadata set as
   the Endpoint executable target. Existing Release custom identity and builder
   commitment semantics remain unchanged; no field is overloaded.
3. The canonical descriptor has exactly `schema`, `platform`,
   `release_identity`, `release_version`, `files`; schema is
   `ardents-protected-endpoint-artifact-v2`, maximum 16 KiB. The thirteen
   SHA-256 entries bind the Endpoint and document worker executables, the
   reader and publisher worker templates and sockets, `50-ardents-text.rules`,
   `ardents-text.conf`, `ardents-endpoint.service`, and the following lifetime
   resources: `ardents-worker-lifetime-linux-amd64`, `ardents-reader-lifetime@.service`,
   `ardents-publisher-lifetime@.service` and `ardents-worker-lifetime.conf`.
   Enrollment rejects the retired v1 schema, missing, additional or mixed
   members, duplicate fields and noncanonical bytes. The current v6 protected
   distribution has 19 manifest entries within the 32-entry limit.
   The first protected v2 install uses independently enrolled complete v2
   inputs. Subsequent v2 generations use the existing replacement and Release
   floor rules. A v1 protected installation cannot serve as its predecessor.
   The retained non-secret lifetime connection identifies one activation and
   its original Endpoint process. Closing it ends the unprivileged lifetime
   service. The manager retires its bound worker cgroup. See
   [the mechanism decision](../research/records/r-175-worker-stop.md).
4. The protected installation owner requires two fresh opaque authorizations
   from identical admitted metadata, local environment and reference time.
   Require equal Targets floors/digest, release identity/version, platform,
   architecture, environment and Network. Match descriptor facts to both
   Decisions, its Endpoint digest to the executable Decision, and every actual
   resource byte to its descriptor digest. A second `no-update` evaluation
   after shared floors commit does not waive authorization.
5. Existing general/headless v3 acceptance retains its existing scope, never
   protected readiness. Protected installation requires the complete group;
   partial group presence refuses at every maintained enrollment boundary.
   Authentication alone never grants execution. Existing executable replacement
   cannot substitute a generation authorization for its program proof.
6. A root-controlled local installation binding records generation digest,
   both target facts and exact installed plan/unit-output digests; it grants no
   authority independently. Changed resources with unchanged executable still
   require a strictly newer accepted generation release. Equal version with a
   different generation refuses. Restart re-verifies the selected generation
   and real unit/account/executable/MainPID/InvocationID, retaining all durable
   floors and honest Service continuity limitations.
7. Replacement joins the predecessor fixed system unit before transition,
   retains recoverable complete generations and refuses mixed-generation
   readiness. Filesystem publication and system-manager transitions are not
   one atomic transaction. Exact staging/recovery commands remain bounded
   implementation handoff work under the current owners.

On 2026-11-28 the Product Owner limited the running Endpoint’s installation
integrity guarantee to startup. Each restart verifies the generation and service
again. Network operations rely on their original authority and cancellation
after the installation inspection closes.

## Consequences and verification

The installation owner must compose two authenticated targets; enrollment-only
or packaging-only changes cannot close that boundary. Authentic signed metadata
delivery remains an explicit operator prerequisite, not a new signing service.
Project-controlled builder records are not independent reviewers or builders.

R-170's disposable probes prove current manifest/projection and shared-floor
Release behavior, including different target bytes and substitution refusals.
They do not implement this descriptor or qualify installed Ubuntu behavior.
Required causal controls cover incomplete inventory, substitution, mismatched
proofs/metadata/release/version, crash recovery and actual unit identity before
effects. Full installed two-Endpoint publish/read/refresh/withdraw/restart on
both Carriers and systemd/cgroup containment remain separate acceptance.
