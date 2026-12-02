//go:build !linux

package durablefile

import (
	"io"
	"os"
)

func openBoundedFile(path string) (*os.File, error) {
	return os.Open(path)
}

func readBoundedBytes(path string, buffer []byte) (int, error) {
	file, err := openBoundedFile(path)
	if err != nil {
		return 0, err
	}
	size, readErr := io.ReadFull(file, buffer)
	closeErr := file.Close()
	if readErr != io.EOF && readErr != io.ErrUnexpectedEOF && readErr != nil {
		return 0, readErr
	}
	return size, closeErr
}
