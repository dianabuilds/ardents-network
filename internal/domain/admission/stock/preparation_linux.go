//go:build linux

package stock

import (
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/attempts"
)

// PreparePresentationHistory initializes the installed participant's exclusively
// born role directory under its authenticated Network and observed clock. No
// holder, Permission, blinded requests or ready tokens survive preparation.
func PreparePresentationHistory(root string, network [32]byte, clock func() time.Time) error {
	journal, err := attempts.Open(root, network, clock)
	if err != nil {
		return err
	}
	return journal.Close()
}
