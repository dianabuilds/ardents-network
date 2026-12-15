// Package lineguard holds an operator-provisioned Linux line lifetime.
// The isolated launcher owns policy and hands off its sole kernel socket
// by exec. Only a separate confined operator may consume fixed kernel
// transitions and read their counters. Neither process grants a budget.
package lineguard
