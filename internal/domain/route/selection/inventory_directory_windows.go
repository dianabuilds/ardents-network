package selection

// Go 1.27's os.ReadDir passes this directory-only flag to os.OpenFile.
// Its Windows implementation checks the opened handle before returning it.
// Keep it with the selected toolchain until Go exposes a directory open.
const inventoryDirectoryFlag = 0x04000
