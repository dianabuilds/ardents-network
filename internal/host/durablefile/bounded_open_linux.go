package durablefile

import (
	"os"
	"syscall"
)

// These reads are synchronous and own a new descriptor until EOF or the size
// bound. On Linux, os.Open tries to make the descriptor pollable. Regular disk
// files cannot be registered with epoll, which makes that attempt and the
// nonblocking flag changes redundant. An already blocking descriptor passed
// to os.NewFile retains ordinary os.File read, error and close semantics.
func openBoundedFile(path string) (*os.File, error) {
	fd, err := openBoundedDescriptor(path)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func openBoundedDescriptor(path string) (int, error) {
	for {
		fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return -1, &os.PathError{Op: "open", Path: path, Err: err}
		}
		return fd, nil
	}
}

// This descriptor is private to one synchronous read; no caller can close or
// poll it while the bounded reader is active.
func readBoundedBytes(path string, buffer []byte) (int, error) {
	fd, err := openBoundedDescriptor(path)
	if err != nil {
		return 0, err
	}
	size := 0
	for size < len(buffer) {
		var n int
		n, err = syscall.Read(fd, buffer[size:])
		if err == syscall.EINTR {
			continue
		}
		if err != nil || n == 0 {
			break
		}
		size += n
	}
	closeErr := syscall.Close(fd)
	if err != nil {
		return 0, &os.PathError{Op: "read", Path: path, Err: err}
	}
	if closeErr != nil {
		return 0, &os.PathError{Op: "close", Path: path, Err: closeErr}
	}
	return size, nil
}
