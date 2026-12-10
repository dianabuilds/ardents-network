//go:build linux && endpoint_pair_native && document_worker_installed

package endpointinstalled_test

import (
	"context"
	"errors"
	"io"
	"os"
	"time"
)

// continuedJourneyInput holds later bytes until the same installed participants
// have imported their next-window permissions. The prefix bytes travel first.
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

// journeyFirstPayload signals the controller only after the installed CLI
// has delivered genuine body bytes from its original Stream.
type journeyFirstPayload struct {
	out  io.Writer
	path string
}

func (output *journeyFirstPayload) Write(body []byte) (int, error) {
	n, err := output.out.Write(body)
	if err == nil && n != 0 && output.path != "" {
		err = os.WriteFile(output.path, nil, 0600)
		output.path = ""
	}
	return n, err
}
