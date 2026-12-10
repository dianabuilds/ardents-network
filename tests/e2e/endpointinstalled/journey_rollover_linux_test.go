//go:build linux && endpoint_pair_native && document_worker_installed

package endpointinstalled_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// continuedJourneyInput holds the next segment of the same input until the
// controller finishes observing the preceding phase.
type continuedJourneyInput struct {
	ctx    context.Context
	source io.Reader
	resume string
	ready  bool
}

func (input *continuedJourneyInput) Read(body []byte) (int, error) {
	if !input.ready {
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		for !input.ready {
			_, err := os.Stat(input.resume)
			if err == nil {
				input.ready = true
				break
			}
			if !errors.Is(err, os.ErrNotExist) {
				return 0, err
			}
			select {
			case <-input.ctx.Done():
				return 0, input.ctx.Err()
			case <-tick.C:
			}
		}
	}
	return input.source.Read(body)
}

// journeyRolloverOutput records genuine CLI output at both probe boundaries.
type journeyRolloverOutput struct {
	out       io.Writer
	parent    string
	partBytes int
	written   int
}

func (output *journeyRolloverOutput) Write(body []byte) (int, error) {
	n, err := output.out.Write(body)
	before := output.written
	output.written += n
	if err == nil {
		for i, phase := range []string{"rollover-first-payload", "rollover-reserve-payload"} {
			boundary := (i + 1) * output.partBytes
			if before < boundary && output.written >= boundary {
				stamp := time.Now().UTC().Format(time.RFC3339Nano)
				path := filepath.Join(output.parent, phase)
				if err := os.WriteFile(path+".pending", []byte(stamp), 0600); err != nil {
					return n, err
				}
				if err := os.Rename(path+".pending", path); err != nil {
					return n, err
				}
			}
		}
	}
	return n, err
}
