//go:build linux || darwin

package selection

import "syscall"

const inventoryDirectoryFlag = syscall.O_DIRECTORY
