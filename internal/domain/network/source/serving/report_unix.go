//go:build linux || darwin

package serving

import (
	"context"
	"encoding/json"
	"github.com/dianabuilds/ardents-network/internal/host/commandoutput"
	"io"
)

// WriteFailureReport projects the original failure onto the bounded command report.
func WriteFailureReport(out io.Writer, phase string, operation error) error {
	facts := DescribeFailure(operation)
	raw, err := json.Marshal(struct {
		Operation string `json:"operation"`
		Phase     string `json:"phase"`
		Outcome   string `json:"outcome"`
		First     string `json:"first_owner,omitempty"`
		Cleanup   string `json:"cleanup_owner,omitempty"`
	}{"source.serve", phase, "failed", facts.FirstOwner, facts.CleanupOwners})
	if err != nil {
		return err
	}
	return commandoutput.WriteReport(context.Background(), out, append(raw, '\n'))
}
