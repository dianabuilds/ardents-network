//go:build linux || darwin

package artifacts

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
)

func outputHelperProgram() (string, error) {
	if runtime.GOOS == "linux" {
		return "/proc/self/exe", nil
	}
	program, err := os.Executable()
	if err == nil && !filepath.IsAbs(program) {
		err = errOutputProcess
	}
	return program, err
}

func outputProcessFiles(input, status, target *os.File) []*os.File {
	return []*os.File{input, status, nil, target}
}

func outputHelperFiles() (func([]byte) error, *os.File) {
	signal.Ignore(syscall.SIGPIPE)
	return func(raw []byte) error {
		return writeNativeOutput(context.Background(), raw, func(data []byte) (int, error) {
			return syscall.Write(3, data)
		})
	}, os.Stdout
}
