//go:build linux || darwin

package commandoutput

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

func outputProcessAttributes(input, status, target *os.File) *os.ProcAttr {
	// Put the helper outside the terminal's foreground signal group before
	// exec. The owner translates signals into cancellation and still joins
	// the helper. The inherited output is usable with TOSTOP enabled
	// because it is outside the helper's controlling session.
	return &os.ProcAttr{
		Env:   []string{},
		Files: []*os.File{input, status, nil, target},
		Sys:   &syscall.SysProcAttr{Setsid: true},
	}
}

func outputHelperFiles() (func([]byte) error, *os.File) {
	signal.Ignore(syscall.SIGPIPE)
	return func(raw []byte) error {
		return writeNativeOutput(context.Background(), raw, func(data []byte) (int, error) {
			return syscall.Write(3, data)
		})
	}, os.Stdout
}
