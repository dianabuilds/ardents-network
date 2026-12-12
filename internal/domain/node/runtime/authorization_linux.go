package runtime

import (
	"context"
	"crypto/tls"
	"errors"
	"os"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/authorization"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	nodeadmission "github.com/dianabuilds/ardents-network/internal/domain/node/admission"
	nodeplan "github.com/dianabuilds/ardents-network/internal/domain/node/plan"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
)

// The original process retains its own TLS inputs, delegated signer and provider
// allowance through physical Route join. No request can select any of these.
type authorizationInvocation struct {
	nodeLifetime
	plan     nodeplan.AuthorizationPlan
	inputs   artifacts.PlatformInputs
	material *credentialMaterial
	signer   *authorization.Store
}

func startAuthorization(ctx context.Context, authority role.Authority, plan nodeplan.AuthorizationPlan, retained bool) (_ RuntimeInvocation, result error) {
	if ctx == nil || authority.Current == nil || !plan.ValidInvocation() || plan.HostingRoot == "" {
		return nil, errors.New("original Authorization declaration invalid")
	}
	f := &authorizationInvocation{nodeLifetime: newNodeLifetime(ctx, authority, "Authorization", plan.ParticipationRoot, plan.SpendRoot, plan.HostingRoot), plan: plan}
	f.hooks = f
	defer func() {
		if result != nil {
			f.deny(result, "startup")
			result = f.joinedStartupFailure(result)
		}
	}()
	if err := f.admission(); err != nil {
		return nil, err
	}
	view, m, err := authority.ObserveMember()
	if err != nil {
		return nil, err
	}
	selected, err := signerObservation(view, m)
	if err != nil {
		return nil, err
	}
	cert, err := f.inputs.ReadRuntime(plan.Certificate, 8192, false, "ardents-authorization")
	if err != nil {
		return nil, err
	}
	key, err := f.inputs.ReadNodeRuntimeKey(plan.PrivateKey, 8192, "ardents-authorization", uint32(os.Geteuid()), uint32(os.Getegid()), false)
	if err != nil {
		return nil, err
	}
	f.material, err = decodeCredential(cert, key)
	if err != nil {
		return nil, err
	}
	if f.material.PublicKey() != m.PublicKey {
		return nil, errors.New("original Authorization TLS key differs")
	}
	if err := f.admission(); err != nil {
		return nil, err
	}
	if err := f.openProducer(retained, m); err != nil {
		return nil, err
	}
	if _, err := f.currentBase(); err != nil {
		return nil, err
	}
	if err := f.openHosting(); err != nil {
		return nil, err
	}
	f.signer, err = authorization.OpenInstalled(f.ctx, plan.SignerInventory, plan.EnrollmentRoot, selected.Scope)
	if err != nil {
		return nil, err
	}
	binding := receivingBinding(view, m)
	if err := f.openReceiving(retained, binding, func() (receiving.Observation, error) { return f.observeReceiving(binding) }); err != nil {
		return nil, err
	}
	if _, err := f.current(); err != nil {
		return nil, err
	}
	if err := f.serve(); err != nil {
		return nil, err
	}
	return f, nil
}

func signerObservation(view network.RuntimeView, member network.Member) (authorization.Observation, error) {
	at := view.ObservedAt()
	profile := view.Profile()
	issuer, err := view.Member(profile.IssuerNodeID, at)
	if err != nil || member.RoleDomain != 2 || member.Subrole != 7 || member.NodeID != view.AuthorizationNodeID() || issuer.RoleDomain != 2 || issuer.Subrole != 6 || issuer.DutyGeneration != profile.IssuerDutyGeneration {
		return authorization.Observation{}, errors.New("original Authorization or Issuer duty unavailable")
	}
	end := profile.NotAfter
	if member.NotAfter().Before(end) {
		end = member.NotAfter()
	}
	if issuer.NotAfter().Before(end) {
		end = issuer.NotAfter()
	}
	return authorization.Observation{At: at, End: end, Scope: admission.PermissionSignerScope{Network: profile.Network, Issuer: issuer.NodeID, Duty: issuer.DutyGeneration, Signer: profile.PermissionSignerKey}}, nil
}

func (f *authorizationInvocation) current() (network.RuntimeView, error) {
	if _, err := f.currentBase(); err != nil {
		return network.RuntimeView{}, err
	}
	if err := f.signer.Check(f.ctx); err != nil {
		return network.RuntimeView{}, f.failedObservation(err, "admission")
	}
	if err := f.inputs.Check(f.ctx); err != nil {
		return network.RuntimeView{}, f.failedObservation(err, "credential")
	}
	return f.currentBase()
}

func (f *authorizationInvocation) observeSigner() (authorization.Observation, error) {
	view, err := f.current()
	if err != nil {
		return authorization.Observation{}, err
	}
	m, err := view.Member(f.authority.Duty.NodeID, view.ObservedAt())
	if err != nil {
		return authorization.Observation{}, err
	}
	return signerObservation(view, m)
}
func (f *authorizationInvocation) Stop()                                    { f.stop() }
func (f *authorizationInvocation) Retirement() (context.Context, time.Time) { return f.retirement() }
func (f *authorizationInvocation) Close() error                             { f.stop(); return f.closeResult() }
func (f *authorizationInvocation) Done() <-chan struct{}                    { return f.done }
func (f *authorizationInvocation) FirstFailure() *FailureDiagnostic         { return f.firstFailure() }
func (f *authorizationInvocation) JoinedOutcome() string                    { return f.joinedOutcome() }
func (f *authorizationInvocation) JoinedFailureOwners() (string, string) {
	return f.joinedFailureOwners()
}
func (f *authorizationInvocation) failedObservation(err error, owner string) error {
	return f.retiredObservation(err, owner)
}
func (f *authorizationInvocation) denyOwner(error) {
	if f.signer != nil {
		f.signer.Deny()
	}
}
func (f *authorizationInvocation) credentialClose() error {
	return errors.Join(f.material.Close(), f.inputs.Close())
}
func (f *authorizationInvocation) certificate() tls.Certificate { return f.material.TLSCertificate() }
func (f *authorizationInvocation) cleanupRole(roleResult error) (func(func(string, error)), error) {
	err := f.signer.Close()
	return func(retain func(string, error)) { retain("admission", err) }, roleResult
}
func (f *authorizationInvocation) listenerConfig() receiver.ReceiverConfig {
	return receiver.ReceiverConfig{ReserveBootstrap: f.reserveBootstrap, DecidePermission: func(ctx context.Context, raw []byte, binding [32]byte) ([]byte, error) {
		return f.signer.Apply(ctx, raw, binding, f.observeSigner)
	}}
}
func (f *authorizationInvocation) reserveBootstrap(ctx context.Context, end time.Time) (func() error, error) {
	if _, err := f.current(); err != nil {
		return nil, err
	}
	const limit = receiver.BootstrapWorkBytes
	held, err := f.budget.Reserve(ctx, hosting.ReservationRequest{Work: f.plan.Work, Termination: f.plan.Termination, WorkUntil: end, HoldUntil: end.Add(5 * time.Second), RequiredWork: hosting.JointTraffic{Tx: limit, Rx: limit, Total: limit}})
	if err != nil {
		return nil, err
	}
	if err := f.confirmReservation(held); err != nil {
		return nil, err
	}
	return held.ReleaseJoined, nil
}
func (f *authorizationInvocation) admit(ctx context.Context, c receiver.Channel, raw []byte) (receiving.Grant, error) {
	class, err := role.AdmissionClass(c.Hello.Purpose)
	if err != nil || class != admission.ControlClass || c.Hello.Purpose != ardp.PurposeAuthorization {
		return receiving.Grant{}, errors.New("original Authorization purpose differs")
	}
	return f.receiving.Accept(ctx, class, raw, c.Hello.Deadline, func() (func() error, error) {
		if _, err := f.current(); err != nil {
			return nil, err
		}
		held, err := f.reserveChannel(ctx, c, class, f.plan.Work, f.plan.Termination)
		if err != nil {
			return nil, err
		}
		if err := f.confirmReservation(held); err != nil {
			return nil, err
		}
		return nodeadmission.HoldIssuerReservation(c, held)
	})
}
