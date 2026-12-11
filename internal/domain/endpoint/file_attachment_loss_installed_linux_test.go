//go:build linux && document_worker_installed

package endpoint_test

import (
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
)

// Retain the original Rendezvous separately from the installed Endpoints.
// A new listener uses the same duty, spend journal and Hosting budget.
type installedFileAttachmentLoss struct {
	original      *receiver.Receiver
	config        receiver.ReceiverConfig
	originalClose error
}

func (loss *installedFileAttachmentLoss) observe(id [32]byte, config receiver.ReceiverConfig, original *receiver.Receiver) {
	if id == installedRecoveryRendezvous {
		loss.config, loss.original = config, original
	}
}

// Cleanup rereads the original actor's joined result after the fault worker
// has been joined. Every other receiver or replacement failure remains fatal.
func (loss *installedFileAttachmentLoss) expectedClose(err error) bool {
	return err != nil && err == loss.originalClose
}
