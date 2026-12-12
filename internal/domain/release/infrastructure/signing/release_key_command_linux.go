package signing

import (
	"context"
	"io"
	"time"

	artifactio "github.com/dianabuilds/ardents-network/internal/host/artifacts"
)

func runReleaseKeys(parent context.Context, role nodeReleaseRole, args []string, out io.Writer) error {
	if len(args) != 1 {
		return artifactio.ErrInput
	}
	var refusal string
	switch role {
	case "source":
		refusal = "source control failed"
	case forwardingReleaseRole:
		refusal = "forwarding artifact preparation refused"
	case joinReleaseRole:
		refusal = "JOIN artifact preparation refused"
	case authorizationReleaseRole:
		refusal = "Authorization artifact preparation refused"
	case descriptorReleaseRole:
		refusal = "Descriptor artifact preparation refused"
	default:
		return artifactio.ErrInput
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	public, err := prepareReleaseKeys(ctx, args[0], nil)
	if err != nil {
		return artifactio.Refuse(err, refusal)
	}
	return writeReleaseKeyReceipt(ctx, out, string(role)+".prepare-release-keys", public)
}
