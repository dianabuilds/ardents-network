package snapshot

import (
	"errors"
	"io"
	"os"
	"runtime"
	"strconv"

	"golang.org/x/sys/unix"
)

var errStage = errors.New("private snapshot stage is unavailable")

// Stage owns the only writable descriptor. Its caller owns the
// previously admitted directory and the storage reservation.
type Stage struct {
	writer     *os.File
	remaining  int64
	failed     bool
	cleanupErr error
}

// OpenStage reserves size bytes in an anonymous file in the borrowed directory.
func OpenStage(directory *os.File, size int64) (*Stage, error) {
	if directory == nil || size < 0 {
		return nil, errStage
	}
	// O_EXCL disallows publishing a directory entry for this anonymous inode.
	flags := unix.O_TMPFILE | unix.O_EXCL | unix.O_RDWR | unix.O_CLOEXEC
	fd, err := unix.Openat(int(directory.Fd()), ".", flags, 0o600)
	runtime.KeepAlive(directory)
	if err != nil {
		return nil, err
	}
	writer := os.NewFile(uintptr(fd), "private snapshot stage")
	if size > 0 {
		if err := unix.Fallocate(fd, 0, 0, size); err != nil {
			return nil, errors.Join(err, writer.Close())
		}
	}
	return &Stage{writer: writer, remaining: size}, nil
}

func (stage *Stage) Write(block []byte) (int, error) {
	if stage.writer == nil || stage.failed || int64(len(block)) > stage.remaining {
		stage.failed = true
		return 0, errStage
	}
	n, err := stage.writer.Write(block)
	stage.remaining -= int64(n)
	stage.failed = err != nil || n != len(block)
	if err == nil && stage.failed {
		err = io.ErrShortWrite
	}
	return n, err
}

// Finish hands off the same inode through a read-only descriptor. Close joins
// any remaining writer and retains the cleanup result from a failed handoff.
func (stage *Stage) Finish() (*os.File, error) {
	if stage.writer == nil || stage.failed || stage.remaining != 0 || stage.cleanupErr != nil {
		return nil, errors.Join(errStage, stage.cleanupErr)
	}
	writer := stage.writer
	original, err := writer.Stat()
	if err != nil {
		return nil, err
	}
	path := "/proc/self/fd/" + strconv.FormatUint(uint64(writer.Fd()), 10)
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	reader := os.NewFile(uintptr(fd), "private snapshot source")
	observed, err := reader.Stat()
	if err != nil || !observed.Mode().IsRegular() || !os.SameFile(original, observed) {
		err = errors.Join(errStage, err)
	} else if err = stage.Close(); err == nil {
		return reader, nil
	}
	if closeErr := reader.Close(); closeErr != nil {
		stage.cleanupErr = errors.Join(stage.cleanupErr, closeErr)
		err = errors.Join(err, closeErr)
	}
	return nil, err
}

// Close returns the retained result of closing the stage's own descriptors.
func (stage *Stage) Close() error {
	if writer := stage.writer; writer != nil {
		stage.writer = nil
		if err := writer.Close(); err != nil {
			stage.cleanupErr = errors.Join(stage.cleanupErr, err)
		}
	}
	return stage.cleanupErr
}
