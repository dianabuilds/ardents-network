# Native calls at their product owners

Shared native mechanisms and the rules for introducing or retiring one belong
to the [repository layout](repository-layout.md#host-operations-and-package-boundaries).
This index locates the remaining use-case files with direct native API calls.
Each row names the product effect those calls serve. Inspect the owner before
extracting a primitive. A listed call still needs a behavioral justification
when it changes.

`TestDirectNativeCallsHaveRegisteredOwners` matches production Go source inside
`internal`, including build-tagged files. It checks syscall libraries, account
lookup, subprocesses, the system bus, procfs and cgroup paths. Portable file and
socket I/O, packaging scripts and unit contents also require review at their
own entry points. The [package map](package-map.md) records concrete imports.

| Product package | Files with direct native use | Responsibility |
|---|---|---|
| `internal/application/console` | `descriptors_linux.go` | Interrupt terminal input and verify owned descriptors. |
| `internal/application/document/localread` | `presentation_stage_linux.go` | Stage local output until authenticated completion; terminal presentation must not expose provisional bytes. |
| `internal/application/document/worker` | `worker_process_linux.go` | Identify the fixed worker process and its local attachment. |
| `internal/application/endpointstream/client` | `dial.go` | Identify `EPIPE` from writes to the original Unix socket so the console can drain its ordered response and Terminal after sending stops. |
| `internal/application/endpointstream/server` | `admission_linux.go`, `peer_hangup_linux.go` | After joining the AAI4 setup reader, peek at one byte on the original local socket without blocking or consuming it. Queued input, EOF or a socket error refuses handoff before ready. Once ready is written, observe full hangup and socket errors on the original AF_UNIX attachment independently of frame I/O. |
| `internal/application/endpointstream/targetlink` | `private_file_unix.go` | Admit only the selected private Target Link file. |
| `internal/diagnostics/command` | `capture.go`, `evidence.go`, `main.go`, `monitor.go`, `monitor_metrics.go`, `report.go`, `view.go` | Run explicitly requested local diagnostics, join the child and collect selected host counters. |
| `internal/diagnostics/logstore` | `inventory_linux.go`, `store_linux.go` | Keep diagnostic files within the selected private directory. |
| `internal/domain/admission/attempts` | `journal.go`, `root_unix.go`, `store.go` | Serialize authority journals, constrain key or declaration reads, or identify the explicitly selected local console. These operations guard spend and issuance. |
| `internal/domain/admission/console` | `descriptor_unix.go` | Serialize authority journals, constrain key or declaration reads, or identify the explicitly selected local console. These operations guard spend and issuance. |
| `internal/domain/admission/issuance` | `platform_unix.go` | Serialize authority journals, constrain key or declaration reads, or identify the explicitly selected local console. These operations guard spend and issuance. |
| `internal/domain/admission/issuerprofile/signing` | `platform_unix.go` | Serialize authority journals, constrain key or declaration reads, or identify the explicitly selected local console. These operations guard spend and issuance. |
| `internal/domain/admission/quota` | `ledger_unix.go` | Serialize authority journals, constrain key or declaration reads, or identify the explicitly selected local console. These operations guard spend and issuance. |
| `internal/domain/admission/spending` | `lease_unix.go`, `lease_windows.go`, `sync_unix.go`, `sync_windows.go` | Hold the original spend lease, check native file ownership and link identity, and sync the retained journal directory. |
| `internal/domain/custody/command` | `terminal_line_linux.go`, `terminal_line_windows.go` | Enforce custody of secret input, output and exclusive vault state. |
| `internal/domain/custody/delivery` | `private_permission_linux.go`, `private_permission_windows.go` | Enforce custody of secret input, output and exclusive vault state. |
| `internal/domain/custody` | `durability_windows.go`, `vault_access_nonwindows.go`, `vault_access_windows.go`, `vault_lock_nonwindows.go`, `vault_lock_windows.go` | Retain the Vault directory identity, verify owner access and hold its exclusive lease through the operation. Preserve native Windows write-through publication. |
| `internal/domain/endpoint` | `declarations_linux.go`, `history_preparation_linux.go`, `permission_handover_linux.go` | Read original local declarations and retained permission or history state during preparation. |
| `internal/domain/endpoint/generation` | `directory_unix.go`, `file_unix.go`, `snapshot_unix.go` | Retain the exact verified generation and reject substitution. |
| `internal/domain/endpoint/launch` | `endpoint_account_linux.go`, `installed_files_linux.go`, `installed_inspection_linux.go`, `mutable_directory_linux.go`, `platform_generation_linux.go`, `platform_observation_linux.go`, `root_ownership_unix.go`, `staged_file_linux.go`, `startup_inspection_linux.go` | Bind the installed account, declared paths, executable and original process before effects. |
| `internal/domain/endpoint/plan` | `custody_unix.go` | Bind a retained custody input to its declared owner. |
| `internal/domain/endpoint/publisher` | `snapshot_storage_linux.go` | Check the private directory before reserving publication storage. |
| `internal/domain/enrollment` | `file_unix.go`, `infrastructure_process_linux.go`, `infrastructure_snapshot_linux.go` | Bind installation receipts to the original process, protected file and generation. |
| `internal/domain/hosting/counters` | `read_darwin.go`, `read_linux.go` | Retain exclusive accounting state or sample interface counters for the original resource reservation. |
| `internal/domain/hosting` | `period_lease_unix.go` | Retain exclusive accounting state or sample interface counters for the original resource reservation. |
| `internal/domain/network/duty` | `inspection_linux.go` | Bind signed input and retained producer state to the original private file or lease. |
| `internal/domain/network/source/inspection` | `inspection_linux.go` | Bind signed input and retained producer state to the original private file or lease. |
| `internal/domain/network/source/preparation` | `state_files_linux.go` | Bind signed input and retained producer state to the original private file or lease. |
| `internal/domain/network/state/durable` | `filesystem_unix.go`, `filesystem_windows.go`, `inspection_linux.go` | Bind signed input and retained producer state to the original private file or lease. |
| `internal/domain/node/provisioning/infrastructure` | `epoch_provision_linux.go`, `epoch_signing_linux.go`, `node_provision_linux.go`, `profile_signing_linux.go`, `token_material_linux.go` | Read explicitly selected provisioning inputs and create protected keys and artifacts under the requested target root. |
| `internal/domain/node/provisioning/networkpreparation` | `prepare_linux.go` | Read explicitly selected provisioning inputs and create protected keys and artifacts under the requested target root. |
| `internal/domain/node/provisioning/sourcegenesis` | `artifacts_linux.go`, `keys_linux.go`, `plan_linux.go` | Read explicitly selected provisioning inputs and create protected keys and artifacts under the requested target root. |
| `internal/domain/node/runtime` | `credential_unix.go` | Verify access to the private credential before starting the role. |
| `internal/domain/publication/durable` | `lease_unix.go`, `lease_windows.go` | Pin original publication and instance state through commit and retirement. |
| `internal/domain/publication/instance` | `custody_unix.go` | Pin original publication and instance state through commit and retirement. |
| `internal/domain/reachability/store` | `lease_unix.go`, `lease_windows.go` | Fence replacement of the descriptor history and synchronize durable effects. |
| `internal/domain/release` | `history_native_unix.go`, `history_native_windows.go` | Bind signed release files, journal identity or repair evidence to the original generation. |
| `internal/domain/release/infrastructure/launch` | `node_repair_linux.go`, `repair_linux.go`, `source_repair_linux.go` | Bind signed release files, journal identity or repair evidence to the original generation. |
| `internal/domain/release/infrastructure/signing` | `node_release_arguments_linux.go`, `node_release_linux.go`, `release_key_command_linux.go`, `source_release_linux.go` | Bind signed release files, journal identity or repair evidence to the original generation. |
| `internal/domain/route/introduction` | `slot_history_unix.go`, `slot_history_watch_darwin.go`, `slot_history_watch_linux.go` | Pin and monitor original Introduction slot history to prevent reuse. |
| `internal/domain/route/selection` | `root_permissions_unix.go` | Enforce owner-only access to retained Entry state. |
| `internal/domain/route/transport` | `socket_retirement_posix.go`, `socket_retirement_windows.go` | Observe physical socket termination before releasing Route ownership. |
