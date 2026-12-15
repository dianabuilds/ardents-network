// Package lineguard holds an operator-provisioned Linux line lifetime.
// The isolated launcher owns policy and hands off its sole kernel socket
// by exec. This process issues no network commands and grants no budget.
package lineguard
