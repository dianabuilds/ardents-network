//go:build !linux

package localread

import "os"

func openPresentationStage() (*os.File, error) {
	return nil, ErrOpenPresentationStage
}
