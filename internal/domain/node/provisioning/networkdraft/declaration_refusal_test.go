package networkdraft

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestPublicPreparationRetainsDeclarationRefusal(t *testing.T) {
	for _, operation := range []string{"prepare-initial-node-record", "prepare-initial-epoch", "prepare-closed-profile"} {
		if _, _, err := Prepare(operation, []byte(`{"schema":null}`)); err != ErrUnavailable || !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s declaration refusal: %v", operation, err)
		}
	}
	// Valid outer fields and hexadecimal spellings reach the private nested
	// decoders. Their failures must remain the public preparation refusal.
	for _, tc := range []struct{ name, nodes, keys string }{
		{"missing node field", `[{}]`, `[]`},
		{"null node field", `[{"node_id":null}]`, `[]`},
		{"missing token key field", `[]`, `[{}]`},
		{"duplicate token key field", `[]`, `[{"window_start":"2033-05-22T05:00:00Z","class":1,"class":1,"spki":"01"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"schema":"ardents-closed-profile-plan-v1","network_id":"%[1]s","state_generation":"%[1]s","epoch_digest":"%[1]s","issuer_node_id":"%[1]s","issuance_authority_key":"%[1]s","epoch":1,"not_before":"2033-05-22T05:00:00Z","not_after":"2033-05-22T06:00:00Z","nodes":%[2]s,"token_keys":%[3]s}`, strings.Repeat("01", 32), tc.nodes, tc.keys)
			if _, _, err := ClosedProfile([]byte(raw)); err != ErrUnavailable || !errors.Is(err, ErrUnavailable) {
				t.Fatalf("nested refusal: %v", err)
			}
		})
	}
}
