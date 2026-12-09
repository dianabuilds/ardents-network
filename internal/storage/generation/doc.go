// Package generation owns the shared content-addressed generation naming,
// canonical watermark format and state-* pruning rule used by Network duty
// and Route selection. SHA256Hex names bytes; encoding/hex32 checks the exact
// lowercase name grammar. LoadWatermark uses the caller's bounded reader and
// refusal text. ReplaceWatermark delegates durable replacement to durablefile;
// CleanupGenerations selects entries for its ordered removal and directory sync.
//
// This package owns no root, lease, record schema, authority or transaction.
// Callers retain exclusive custody, select current and previous generations,
// and order generation publication, watermark, current pointer and pruning.
// Persisted bytes and existing histories require no migration.
package generation
