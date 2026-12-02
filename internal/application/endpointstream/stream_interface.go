package endpointstream

import (
	"context"
	"io"
	"time"
)

// ReaderTimeout bounds the initial local Reader setup. An accepted transfer
// retains the original caller lifetime and separately bounded Connections.
const ReaderTimeout = 60 * time.Second

// PublisherSetupTimeout bounds initial local publication, including its admission.
const PublisherSetupTimeout = 10 * time.Minute

// BoundedByteStreamDirectionalLimit is the per-direction bound for the qualification byte stream.
const BoundedByteStreamDirectionalLimit uint64 = 8 << 20

// Stream is one authenticated opaque Application byte stream. Read and Write
// may proceed concurrently; the transport splits writes into frames of at
// most 16 KiB. CloseInput delivers EOF to the Service while preserving Read
// for its response. The implementation must close the read direction and
// publish exactly one non-empty Done result when the Service Connection
// terminates. Write and CloseInput preserve their frame order, while Close may
// run concurrently to interrupt either operation, joins the attachment's owned
// work, and is safe to repeat after Done. The first terminal outcome is final.
// Callers must not interpret EOF without the Done result as semantic success.
type Stream interface {
	io.ReadWriteCloser
	CloseInput() error
	Done() <-chan Outcome
}

// Interface opens one Target Link without accepting Network or Route facts.
// The link is non-empty and at most 512 bytes. The context governs both setup
// and the returned Stream lifetime. An implementation may return Refuse for a
// classified denial; every other error is exposed as ServiceUnavailable by
// the server Adapter. No operation retries or opens an alternate Target Link.
type Interface interface {
	Open(context.Context, Request) (Stream, error)
}
