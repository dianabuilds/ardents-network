//go:build linux || darwin

package serving

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"os"

	"github.com/dianabuilds/ardents-network/internal/domain/network/source/servingdeclaration"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
)

// acquireInputs retains the original serving declaration and its declared
// credentials. On failure it joins every already opened input.
func acquireInputs(ctx context.Context, path string, observe func(string, *os.File)) (_ *artifacts.ObservedInputs, plan servingdeclaration.ServingDeclaration, result error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, plan, artifacts.ErrObservedInput
	}
	inputs := artifacts.NewObservedInputs(ctx, observe)
	defer func() {
		if result != nil {
			result = errors.Join(result, inputs.Close())
		}
	}()
	first, err := inputs.Acquire(path, 16<<10, false)
	if err != nil {
		return nil, plan, err
	}
	plan, err = servingdeclaration.DecodeServingDeclaration(first.Bytes())
	if err != nil || !ValidDeclaration(plan) {
		return nil, plan, artifacts.ErrObservedInput
	}
	for i, path := range []string{plan.Certificate, plan.PrivateKey, plan.ClientRoot} {
		bound := int64(64 << 10)
		if i == 1 {
			bound = 16 << 10
		}
		if _, err = inputs.Acquire(path, bound, i == 1); err != nil {
			return nil, plan, err
		}
	}
	return inputs, plan, nil
}

// ReadConfig verifies the declaration and transport credentials at startup.
// Only decoded configuration may outlive the original file descriptors.
func ReadConfig(ctx context.Context, path string) (config state.Config, result error) {
	inputs, plan, err := acquireInputs(ctx, path, nil)
	if err != nil {
		return state.Config{}, &Terminal{FirstOwner: "input", First: err}
	}
	defer func() {
		closeErr := inputs.Close()
		if result = errors.Join(result, ctx.Err()); result != nil || closeErr != nil {
			if key, ok := config.Source.ServeCertificate.PrivateKey.(ed25519.PrivateKey); ok {
				clear(key)
			}
			config = state.Config{}
			result = &Terminal{FirstOwner: "input", First: result, InputClose: closeErr}
		}
	}()
	config, err = (*state.AuthorityDeclaration)(plan.Network).Config()
	if err != nil {
		return config, err
	}
	info, err := os.Stat(config.Root)
	if err != nil || !info.IsDir() {
		return config, errors.Join(errors.New("prepared State unavailable"), err)
	}
	files := inputs.Files()
	config.Source.ServeCertificate, err = tls.X509KeyPair(files[1].Bytes(), files[2].Bytes())
	if err != nil {
		return config, err
	}
	config.Source.ServeClientRootPEM = append([]byte(nil), files[3].Bytes()...)
	config.Source.ServeAddress = plan.Address
	config.Source.ServeClientKeyDigests = append([][32]byte(nil), plan.ClientPins...)
	config.LocalRoleStateRoot = plan.ParticipationRoot
	return config, inputs.Check()
}
