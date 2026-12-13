// Package closedprofile owns the hourly ARDCPR03 and delegated ARDCPR04
// grammars, unsigned preparation, versioned signing transcripts and verification.
// It receives no private key. Its public token-key adapter delegates
// canonical SPKI validation to Admission's issuerprofile leaf.
// State alone joins verified entries to its current Epoch and commits acceptance.
package closedprofile
