package commandoutput

import (
	"context"
	"errors"
	"io"
	"os"
	"time"
)

func writeCLIOutput(parent context.Context, out io.Writer, raw []byte) error {
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	file, native := out.(*os.File)
	if !native {
		return writeDirect(ctx, out, raw)
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		return writeDirect(ctx, out, raw)
	}
	if info.Mode()&(os.ModeNamedPipe|os.ModeCharDevice) == 0 {
		return errors.New("command report requires interruptible output")
	}
	return writeOutputProcess(ctx, file, raw)
}
