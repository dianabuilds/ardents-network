// Package snapshot verifies and streams a selected local file on Linux and
// macOS. On Linux it also reserves anonymous storage and hands off an immutable
// read-only descriptor. Callers own authorization, quotas and publication.
package snapshot
