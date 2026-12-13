package admission

import (
	"encoding/hex"
	"encoding/json"
	"testing"
)

func TestSignerRegistrationCommitsOnlyMatchingIndependentInputs(t *testing.T) {
	key := func(v byte) string { x := [32]byte{v}; return hex.EncodeToString(x[:]) }
	base := ActivationRegistration{Schema: "ardents-admission-registration-v1", Network: key(1), Issuer: key(2), DutyGeneration: 3, Role: "reader", PublicKeys: [2]string{key(4), key(5)}}
	for _, failure := range []string{"", "same-slot", "same-role-key", "wrong-role", "other-duty", "noncanonical", "signer-is-input"} {
		t.Run("registration/"+failure, func(t *testing.T) {
			r, p := base, base
			p.Role = "publisher"
			p.PublicKeys = [2]string{key(6), key(7)}
			signer := [32]byte{8}
			switch failure {
			case "same-slot":
				r.PublicKeys[1] = r.PublicKeys[0]
			case "same-role-key":
				p.PublicKeys[0] = r.PublicKeys[1]
			case "wrong-role":
				p.Role = "reader"
			case "other-duty":
				p.DutyGeneration++
			case "signer-is-input":
				signer = [32]byte{7}
			}
			x, _ := json.Marshal(r)
			y, _ := json.Marshal(p)
			x = append(x, '\n')
			y = append(y, '\n')
			if failure == "noncanonical" {
				x = append(x, '\n')
			}
			scope, err := RegisteredInputs(x, y, signer)
			if (err == nil) != (failure == "") {
				t.Fatal("registration", err)
			}
			if err == nil && (scope.Duty != 3 || scope.Issuer != [32]byte{2} || scope.Network != [32]byte{1} || scope.Signer != signer) {
				t.Fatal("registration scope changed")
			}
		})
	}
}
