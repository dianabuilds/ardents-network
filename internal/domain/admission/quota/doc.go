// Package quota owns the issuer duty's durable permission debits, rolling duty
// limit and exact retries. Its retained journal records the debit and the
// current duty's post-commit observation.
//
// Only a committed transaction can create a DebitConfirmation. Keys,
// signatures and physical capacity belong to other owners.
package quota
