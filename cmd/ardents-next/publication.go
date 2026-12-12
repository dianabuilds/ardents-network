package main

import (
	"context"
	"encoding/json"
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/publication/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/instance"
	"github.com/dianabuilds/ardents-network/internal/encoding/hex32"
	"github.com/dianabuilds/ardents-network/internal/encoding/utctime"
)

func runPublication(ctx context.Context, args []string, out io.Writer) int {
	if len(args) == 0 {
		return enrollmentReport(out, "publication-invalid", 2)
	}
	switch args[0] {
	case "prepare-root":
		return preparePublicationRoot(ctx, args, out)
	case "instance-initialize", "instance-successor":
		successor := args[0] == "instance-successor"
		if successor && len(args) != 7 || !successor && len(args) != 5 {
			return enrollmentReport(out, "instance-invalid", 2)
		}
		network, ok := hex32.Decode(args[len(args)-3])
		if !ok {
			return enrollmentReport(out, "instance-invalid", 2)
		}
		before, ok := utctime.ParseSecond(args[len(args)-2])
		if !ok {
			return enrollmentReport(out, "instance-invalid", 2)
		}
		after, ok := utctime.ParseSecond(args[len(args)-1])
		if !ok {
			return enrollmentReport(out, "instance-invalid", 2)
		}
		config := instance.Config{
			Root: args[1], NetworkID: network, NotBefore: before, NotAfter: after,
		}
		if successor {
			target, ok := hex32.Decode(args[3])
			if !ok {
				return enrollmentReport(out, "instance-invalid", 2)
			}
			request, err := instance.SuccessorRequest(ctx, config, args[2], target)
			return instanceRequestResult(out, request, err)
		}
		request, err := instance.InitializeRequest(ctx, config)
		return instanceRequestResult(out, request, err)
	case "instance-request":
		if len(args) != 2 {
			return enrollmentReport(out, "instance-invalid", 2)
		}
		request, err := instance.ReadRequest(ctx, args[1])
		return instanceRequestResult(out, request, err)
	case "instance-accept":
		if len(args) != 3 && len(args) != 4 {
			return enrollmentReport(out, "instance-invalid", 2)
		}
		raw, err := readBounded(args[2], 1024)
		if err != nil {
			return enrollmentReport(out, "instance-invalid", 2)
		}
		var accepted instance.Acceptance
		if len(args) == 4 {
			accepted, err = instance.AcceptSuccessor(ctx, args[1], raw, args[3])
		} else {
			accepted, err = instance.AcceptResponse(ctx, args[1], raw)
		}
		if err != nil {
			return enrollmentReport(out, "instance-unavailable", 1)
		}
		if json.NewEncoder(out).Encode(struct {
			Outcome    string              `json:"outcome"`
			Acceptance instance.Acceptance `json:"acceptance"`
		}{"instance-response-accepted", accepted}) != nil {
			return 2
		}
		return 0
	default:
		return enrollmentReport(out, "publication-invalid", 2)
	}
}

func preparePublicationRoot(ctx context.Context, args []string, out io.Writer) int {
	if len(args) != 4 {
		return enrollmentReport(out, "publication-invalid", 2)
	}
	target, ok := hex32.Decode(args[2])
	if !ok {
		return enrollmentReport(out, "publication-invalid", 2)
	}
	network, ok := hex32.Decode(args[3])
	if !ok {
		return enrollmentReport(out, "publication-invalid", 2)
	}
	floor, err := durable.PrepareRoot(ctx, durable.Config{
		Root: args[1], Target: target, Network: network,
	})
	if err != nil {
		return enrollmentReport(out, "publication-unavailable", 1)
	}
	if json.NewEncoder(out).Encode(struct {
		Outcome string `json:"outcome"`
		Floor   uint64 `json:"floor"`
	}{"publication-root-prepared", floor}) != nil {
		return 2
	}
	return 0
}

func instanceRequestResult(out io.Writer, request []byte, requestErr error) int {
	if requestErr != nil {
		return enrollmentReport(out, "instance-unavailable", 1)
	}
	if json.NewEncoder(out).Encode(struct {
		Outcome string `json:"outcome"`
		Request []byte `json:"request"`
	}{"instance-request-prepared", request}) != nil {
		return 2
	}
	return 0
}
