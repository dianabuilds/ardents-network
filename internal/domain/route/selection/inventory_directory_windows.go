package selection

// Go 1.27's os.OpenFile passes this directory-only flag to the native
// FILE_DIRECTORY_FILE open, as os.ReadDir does. Keep it with the selected
// toolchain until the standard library exposes a public directory open.
const inventoryDirectoryFlag = 0x04000
