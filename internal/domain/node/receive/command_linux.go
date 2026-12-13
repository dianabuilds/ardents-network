//go:build linux

package receive

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/authorization"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	nodeadmission "github.com/dianabuilds/ardents-network/internal/domain/node/admission"
	descriptorstore "github.com/dianabuilds/ardents-network/internal/domain/reachability/store"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/introduction"
	routereceiver "github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/encoding/strictjson"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
	"github.com/dianabuilds/ardents-network/internal/host/commandoutput"
	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

// RunRouteReceive owns the development receiving Route and its original borrowers.
func RunRouteReceive(ctx context.Context, args []string, out, diagnostic io.Writer) (code int) {
	var joined bool
	var terminalErr, cleanupErr error
	var acceptedPeerOnly bool
	// This defer runs after all owners close, so their failures participate in
	// the single joined report and cannot be hidden by a Carrier observation.
	defer func() {
		if !joined {
			return
		}
		code = reportJoinedRouteReceive(ctx, diagnostic, terminalErr, cleanupErr, acceptedPeerOnly)
	}()
	retainCleanup := func(err error) {
		if err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
			code = 1
		}
	}
	var plan struct {
		Network              *state.AuthorityDeclaration `json:"network"`
		NodeID               [32]byte                    `json:"node_id"`
		SpendRoot            string                      `json:"spend_root"`
		IntroductionRoot     string                      `json:"introduction_root"`
		DescriptorRoot       string                      `json:"descriptor_root"`
		HostingRoot          string                      `json:"hosting_root"`
		Certificate          string                      `json:"certificate"`
		PrivateKey           string                      `json:"private_key"`
		Work                 hosting.Traffic             `json:"work"`
		Termination          hosting.Traffic             `json:"termination"`
		PermissionSignerRoot string                      `json:"permission_signer_root,omitempty"`
		Issuer               *issuer.Plan                `json:"issuer,omitempty"`
	}
	if ctx == nil || len(args) < 1 || args[0] != "receive" || decodeRouteConfig(args[1:], &plan) != nil || plan.Network == nil ||
		!plan.Network.ValidShape() || !pathsyntax.DisjointRoots(plan.Network.Root, plan.SpendRoot, plan.HostingRoot) {
		return 2
	}
	config, err := plan.Network.Config()
	if err != nil {
		return 2
	}
	networkOwner, err := state.Open(config)
	if err != nil {
		return 1
	}
	defer func() {
		retainCleanup(networkOwner.Close())
	}()
	authority := routeAdmissionAuthority{current: networkOwner.CurrentRuntime}
	view, err := networkOwner.CurrentRuntime()
	if err != nil {
		return 1
	}
	m, err := view.Member(plan.NodeID, view.ObservedAt())
	if err != nil {
		return 1
	}
	if err := routereceiver.ValidateCarrier(m.CarrierProfile); err != nil {
		return 1
	}
	if plan.IntroductionRoot != "" && !pathsyntax.DisjointRoots(plan.Network.Root, plan.SpendRoot, plan.HostingRoot, plan.IntroductionRoot) {
		return 2
	}
	duty, err := view.RetainDuty(plan.NodeID, view.ObservedAt())
	if err != nil {
		return 1
	}
	if (m.RoleDomain == 4 && m.Subrole == 3) != (plan.IntroductionRoot != "") {
		return 2
	}
	resolutionDuty := m.RoleDomain == 2 && m.Subrole == 5
	if resolutionDuty != (plan.DescriptorRoot != "") || plan.DescriptorRoot != "" && !pathsyntax.DisjointRoots(plan.Network.Root, plan.SpendRoot, plan.HostingRoot, plan.DescriptorRoot) {
		return 2
	}
	permissionDuty := m.RoleDomain == 2 && m.Subrole == 7
	if permissionDuty != (plan.PermissionSignerRoot != "") || permissionDuty && (m.NodeID != view.AuthorizationNodeID() || !pathsyntax.DisjointRoots(plan.Network.Root, plan.SpendRoot, plan.HostingRoot, plan.PermissionSignerRoot)) {
		return 2
	}
	issuerDuty := m.RoleDomain == 2 && m.Subrole == 6
	if issuerDuty != (plan.Issuer != nil) {
		return 2
	}
	if plan.Issuer != nil && (plan.Issuer.KeyBinding.Issuer != m.NodeID || !pathsyntax.DisjointRoots(plan.Network.Root, plan.SpendRoot, plan.HostingRoot, plan.Issuer.AdmissionRoot, plan.Issuer.KeyRoot, plan.Issuer.ResultRoot)) {
		return 2
	}

	if !pathsyntax.IsCleanAbsolute(plan.Certificate) || !pathsyntax.IsCleanAbsolute(plan.PrivateKey) {
		return 2
	}
	certificate, err := artifacts.ReadOwnerKeyPair(plan.Certificate, plan.PrivateKey)
	if err != nil {
		return 2
	}
	budget, err := hosting.Open(plan.HostingRoot)
	if err != nil {
		return 1
	}
	defer func() {
		retainCleanup(budget.Close())
	}()
	p := view.ProfileBinding()
	receiver := receiving.Receiver{NetworkID: p.Network, StateGeneration: p.Generation, StateDigest: p.EpochDigest, ProfileDigest: p.Digest, NodeID: m.NodeID, DutyGeneration: m.DutyGeneration}
	admissionOwner, err := receiving.Open(plan.SpendRoot, receiver, func() (receiving.Observation, error) { return authority.receiver(receiver, m.NotAfter()) })
	if err != nil {
		return 1
	}
	defer func() {
		retainCleanup(admissionOwner.Close())
	}()
	var introductionRegistry *introduction.Registry
	var reservationMu sync.Mutex
	reservations := make(map[routereceiver.Channel]*hosting.Reservation)
	if m.RoleDomain == 4 && m.Subrole == 3 {
		introductionRegistry, err = introduction.OpenReceivingRegistry(plan.IntroductionRoot, introduction.Binding{NetworkID: p.Network, ProfileDigest: p.Digest, ReceiverNodeID: m.NodeID, ReceiverDutyGeneration: m.DutyGeneration}, admissionOwner)
		if err != nil {
			return 1
		}
		defer func() {
			retainCleanup(introductionRegistry.Close())
		}()
	}
	var descriptorStore *descriptorstore.Store
	if resolutionDuty {
		descriptorStore, err = descriptorstore.Open(descriptorstore.Config{Root: plan.DescriptorRoot, Network: p.Network})
		if err != nil {
			return 1
		}
		defer func() {
			retainCleanup(descriptorStore.Close())
		}()
	}
	var issue func(context.Context, []byte, bool) ([]byte, error)
	if plan.Issuer != nil {
		issuing, opened := issuer.OpenCurrent(ctx, *plan.Issuer, func() (admission.AuthorityFacts, time.Time, error) {
			return authority.issuer(plan.Issuer.KeyBinding.Signer)
		})
		if opened.Outcome != "opened" {
			return 1
		}
		defer func() {
			closed := issuing.Close(context.Background())
			for _, c := range closed.Cleanup {
				if c.Phase != "" && c.Outcome != "closed" {
					retainCleanup(errors.New("issuing owner cleanup " + c.Phase + ": " + c.Outcome))
				}
			}
		}()
		issue = func(ctx context.Context, batch []byte, bootstrap bool) ([]byte, error) {
			kind := quota.Admitted
			if bootstrap {
				kind = quota.Bootstrap
			}
			return issuing.IssueCurrent(ctx, batch, kind).BatchResponse(ctx)
		}
	}
	var decide role.PermissionDecision
	if permissionDuty {
		original := role.Authority{Current: networkOwner.CurrentRuntime, Duty: duty, Profile: p}
		observe := func() (authorization.Observation, error) {
			v, member, err := original.ObserveMember()
			if err != nil {
				return authorization.Observation{}, err
			}
			at := v.ObservedAt()
			profile := v.Profile()
			issuing, err := v.Member(profile.IssuerNodeID, at)
			if err != nil || issuing.RoleDomain != 2 || issuing.Subrole != 6 || issuing.DutyGeneration != profile.IssuerDutyGeneration || v.AuthorizationNodeID() != member.NodeID {
				return authorization.Observation{}, errors.New("authorization signer duty unavailable")
			}
			end := profile.NotAfter
			if member.NotAfter().Before(end) {
				end = member.NotAfter()
			}
			if issuing.NotAfter().Before(end) {
				end = issuing.NotAfter()
			}
			return authorization.Observation{At: at, End: end, Scope: admission.PermissionSignerScope{Network: profile.Network, Issuer: issuing.NodeID, Duty: issuing.DutyGeneration, Signer: profile.PermissionSignerKey}}, nil
		}
		selected, err := observe()
		if err != nil {
			return 1
		}
		signer, err := authorization.Open(ctx, plan.PermissionSignerRoot, selected.Scope)
		if err != nil {
			return 1
		}
		defer func() { retainCleanup(signer.Close()) }()
		decide = func(ctx context.Context, raw []byte, binding [32]byte) ([]byte, error) {
			return signer.Apply(ctx, raw, binding, observe)
		}
	}
	server, err := routereceiver.Listen(ctx, routereceiver.ReceiverConfig{Authority: role.Authority{Current: networkOwner.CurrentRuntime, Duty: duty, Profile: p}, Certificate: certificate, Introduction: introductionRegistry, Issue: issue, DecidePermission: decide, DescriptorStore: descriptorStore,
		ReserveBootstrap: func(ctx context.Context, end time.Time) (func() error, error) {
			reservation, err := budget.Reserve(ctx, hosting.ReservationRequest{
				Work: plan.Work, Termination: plan.Termination,
				WorkUntil: end, HoldUntil: end.Add(5 * time.Second),
				RequiredWork: hosting.JointTraffic{Tx: routereceiver.BootstrapWorkBytes, Rx: routereceiver.BootstrapWorkBytes, Total: routereceiver.BootstrapWorkBytes},
			})
			if err != nil {
				return nil, err
			}
			return reservation.ReleaseJoined, nil
		},
		Admit: func(ctx context.Context, c routereceiver.Channel, raw []byte) (receiving.Grant, error) {
			class, err := role.AdmissionClass(c.Hello.Purpose)
			if err != nil {
				return receiving.Grant{}, err
			}
			return admissionOwner.Accept(ctx, class, raw, c.Hello.InitialEnd(), func() (func() error, error) {
				limit := class.ByteLimit()
				reservation, err := budget.Reserve(ctx, hosting.ReservationRequest{Work: plan.Work, Termination: plan.Termination, WorkUntil: c.Hello.InitialEnd(), HoldUntil: c.Hello.InitialEnd().Add(5 * time.Second), RequiredWork: hosting.JointTraffic{Tx: limit, Rx: limit, Total: limit}})
				if err != nil {
					return nil, err
				}
				if c.Hello.Purpose.AdmissionService() {
					return nodeadmission.HoldIssuerReservation(c, reservation)
				}
				if class != admission.ForwardClass {
					return c.HoldReservation(reservation.ReleaseJoined)
				}
				reservationMu.Lock()
				reservations[c] = reservation
				reservationMu.Unlock()
				return c.HoldForwardReservation(func() error {
					reservationMu.Lock()
					delete(reservations, c)
					reservationMu.Unlock()
					return nil
				}, reservation.ReleaseJoined)
			})
		},
		Refill: func(ctx context.Context, c routereceiver.Channel, original receiving.Grant, remaining uint64, raw []byte, request receiving.ForwardRenewal) (receiving.Grant, error) {
			reservationMu.Lock()
			held := reservations[c]
			reservationMu.Unlock()
			grant, next, err := nodeadmission.RenewChannel(ctx, c, original, remaining, raw, request, admissionOwner, budget, held)
			if next != nil {
				reservationMu.Lock()
				reservations[c] = next
				reservationMu.Unlock()
			}
			return grant, err
		}})
	if err != nil {
		return 1
	}
	if err := json.NewEncoder(commandoutput.Writer(ctx, out)).Encode(map[string]string{"operation": "route.receive", "phase": "listening", "outcome": "original-duty"}); err != nil {
		// The readiness bytes can reach the observer before the writer has
		// joined. A signal in that interval is still ordinary retirement.
		if !errors.Is(err, ctx.Err()) {
			_ = server.Close()
			return 2
		}
	}
	select {
	case <-ctx.Done():
	case <-server.Done():
	}
	terminalErr = server.Close()
	acceptedPeerOnly = server.PeerRetirementOnly()
	joined = true
	return 130
}

// reportJoinedRouteReceive runs only after Receiver and all borrowed owners
// have joined. The physical error remains available for failure diagnostics.
func reportJoinedRouteReceive(ctx context.Context, diagnostic io.Writer, terminalErr, cleanupErr error, acceptedPeerOnly bool) int {
	report, finish := commandoutput.Final(ctx, diagnostic)
	defer finish()
	if cleanupErr != nil || terminalErr != nil && !(ctx.Err() != nil && acceptedPeerOnly) {
		result := errors.Join(terminalErr, cleanupErr)
		_ = json.NewEncoder(report).Encode(map[string]string{"operation": "route.receive", "phase": "joined", "outcome": "failed", "stage": framing.TerminalFailureStage(result)})
		return 1
	}
	_ = json.NewEncoder(report).Encode(map[string]string{"operation": "route.receive", "phase": "joined", "outcome": "canceled"})
	return 130
}

func decodeRouteConfig(args []string, target any) error {
	if len(args) != 2 || args[0] != "--config" {
		return errors.New("invalid arguments")
	}
	raw, err := artifacts.ReadBoundedFile(args[1], 64<<10)
	if err != nil {
		return err
	}
	return strictjson.DecodeObject(raw, target)
}
