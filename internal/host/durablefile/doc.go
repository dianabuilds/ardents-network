// Package durablefile supplies shared filesystem operations
// for owner-only stores. These include bounded reads, exclusive creation,
// staged same-directory replacement, pruning of caller-selected files, owned-root inspection,
// directory synchronization, the exclusive root lease with its strict
// regular-file/single-link identity check and the Windows owner-only root
// DACL creation and read-only validation.
//
// Each consuming package owns its root, marker, lock name and lifetime,
// record schema, authorization policy, and refusal text. The shared lease
// identity check refuses lease files that are non-regular or have multiple
// links.
//
// Responsibility clusters and their tests:
//   - bounded directory inventory: directory_inventory.go (directory_inventory_test.go)
//   - bounded read: bounded_read.go (bounded_read_test.go)
//   - exclusive creation and staged replacement: exclusive_write.go,
//     staged_replace.go (staged_replace_test.go)
//   - caller-selected file pruning: directory_pruning.go (directory_pruning_test.go)
//   - owned-root inspection: root_inspect.go (root_inspect_test.go)
//   - directory sync and root lease: directory_sync_unix.go,
//     directory_sync_windows.go, lease_unix.go (lease_unix_test.go)
//   - Windows owner-only root and file creation: root_creation_windows.go,
//     owner_file_windows.go; existing root and file validation: owner_root_windows.go
//     (owner_root_windows_test.go)
//   - Unix-family (Linux and macOS) inspection port: relative_open_unix.go
//     (relative_open_unix_test.go) owns the directory-relative open;
//     relative_rename_unix.go (relative_rename_unix_test.go) owns the
//     directory-relative atomic rename; inspection_identity_unix.go
//     (inspection_identity_unix_test.go) owns the normalized inode
//     change/modification times and the shared full-identity comparison;
//     inode_times_linux.go and inode_times_darwin.go hold the two Stat_t time
//     field spellings at that boundary.
package durablefile
