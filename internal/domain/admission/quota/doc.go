// Package quota owns the issuer duty's durable permission debits, rolling duty
// limit and exact retries. Reopening v1 retains the records accepted under the
// historical UTC-hour limit. After cutover, all writers for the duty must use
// the rolling policy.
//
// Only a committed transaction can create a DebitConfirmation. Keys,
// signatures and physical capacity belong to other owners.
package quota
