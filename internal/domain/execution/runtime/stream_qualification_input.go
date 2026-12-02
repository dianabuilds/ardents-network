package runtime

import (
	"context"

	"github.com/dianabuilds/ardents-network/internal/application/streamqualification"
)

type streamQualificationRequest struct {
	ctx      context.Context
	supplied []streamqualification.BoundStream
	observe  func(context.Context, streamqualification.Report) error
}

type streamQualificationResult struct {
	report streamqualification.Report
	err    error
}

// streamQualificationInput owns the sole qualification attachment observation.
// The original Invocation useMu owns the one transfer attempt; the bridge runs
// inside this consumer goroutine and owns/closes the attachment and every
// supplied Service stream. No attachment is exported to the caller.
type streamQualificationInput struct {
	init      streamqualification.Init
	request   chan streamQualificationRequest
	result    chan streamQualificationResult
	attempted bool
}
