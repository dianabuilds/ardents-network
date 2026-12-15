//go:build linux

package endpoint

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/administration"
	endpointserver "github.com/dianabuilds/ardents-network/internal/application/endpointstream/server"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	endpointlaunch "github.com/dianabuilds/ardents-network/internal/domain/endpoint/launch"
	endpointpublisher "github.com/dianabuilds/ardents-network/internal/domain/endpoint/publisher"
	endpointreader "github.com/dianabuilds/ardents-network/internal/domain/endpoint/reader"
	"github.com/dianabuilds/ardents-network/internal/domain/execution"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	networkdomain "github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
)

// ErrUnavailable retains an unsuccessful participant operation separately from
// ordinary canceled cleanup after requested shutdown.
var ErrUnavailable = errors.New("installed participant unavailable")

// Progress is a local permission-exchange or publication diagnostic observation.
type Progress struct {
	Phase  string
	Role   string
	Digest [32]byte
}

// Run retains the original installed participant until every IPC, Service and
// root borrower joins. report renders public progress only; it supplies no
// authority. The returned phase contains no paths, keys or remote identities.
func Run(ctx context.Context, root string, report func(context.Context, Progress) error) (phase string, result error) {
	return run(ctx, root, report, nil)
}

// RunLine is restricted to a single original Reader on a separate pair.
func RunLine(ctx context.Context, root string, report func(context.Context, Progress) error, line endpointreader.Line) (string, error) {
	if line == nil || line.Context() == nil || line.Context().Err() != nil {
		return "installed-startup", ErrUnavailable
	}
	return run(ctx, root, report, line)
}
func run(ctx context.Context, root string, report func(context.Context, Progress) error, line endpointreader.Line) (phase string, result error) {
	startupMeasurement := measurement.Begin(runtimeevent.EndpointStartup)
	defer startupMeasurement.End()

	if ctx == nil || report == nil {
		return "", errors.New("invalid participant input")
	}
	phase = "installed-startup"
	if err := ctx.Err(); err != nil {
		// Pre-start refusal is not requested shutdown of an admitted participant.
		return phase, errors.Join(ErrUnavailable, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	headlessRaw, sourceRaw, err := endpointlaunch.ReadStartupPlans(ctx, root)
	if err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	phase = "installed-declarations"
	plan, sourcePlan, err := Declarations(headlessRaw, sourceRaw)
	if err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	if line != nil && plan.Role != "reader" {
		return phase, ErrUnavailable
	}
	local, err := installedLocalConfig(plan)
	if err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	owner, err := executionruntime.New(local)
	if err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	defer func() {
		result = withExecutionCleanup(result, owner.Close())
	}()
	if err := ctx.Err(); err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	phase = "reader-preparation"
	reader, err := owner.Prepare(ctx, local.Grants[0].Principal, execution.Connection)
	if err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	defer func() {
		result = errors.Join(result, reader.Close())
	}()
	check := func() error { return errors.Join(reader.Check(), ctx.Err()) }
	var publisher *executionruntime.Preparation
	if plan.Role == "" {
		phase = "publisher-preparation"
		if err := check(); err != nil {
			return phase, errors.Join(ErrUnavailable, err)
		}
		publisher, err = owner.Prepare(ctx, local.Grants[1].Principal, execution.Administration)
		if err != nil {
			return phase, errors.Join(ErrUnavailable, err)
		}
		defer func() {
			result = errors.Join(result, publisher.Close())
		}()
		readerCheck := check
		check = func() error { return errors.Join(readerCheck(), publisher.Check()) }
	}
	if err := check(); err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	phase = "source-configuration"
	config, err := NetworkConfig(plan, sourcePlan, check)
	if err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	defer clearSourceClientKey(config)
	// Source intake has its own State lifetime. Joined preparation provenance
	// gates permission bootstrap only and cannot stand in for a live worker.
	config.PermitWork = ctx.Err
	config.InitialRefreshBeforeAutomatic = true
	phase = "network-open"
	network, err := state.OpenRetained(config)
	clearSourceClientKey(config)
	if err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	defer func() {
		result = errors.Join(result, network.Close())
	}()
	phase = "network-refresh"
	if _, err := network.RefreshAtStartup(ctx); err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	// State checks the participant context before reading its live authority.
	current := func(caller context.Context) (networkdomain.RuntimeView, error) {
		view, err := network.CurrentRuntimeContext(caller)
		return view, errors.Join(err, ctx.Err())
	}
	present := funding.PresentationGuard(func() (networkdomain.RuntimeView, error) { return current(ctx) })
	authority := funding.ObserveContext(current, network.CurrentRuntimeWitness, present)
	observe := func() (admission.AuthorityFacts, time.Time, error) {
		view, err := authority.CurrentContext(ctx)
		if err != nil {
			return admission.AuthorityFacts{}, time.Time{}, err
		}
		return funding.NetworkFacts(view)
	}
	preparationCheck := check
	check = func() error {
		if err := preparationCheck(); err != nil {
			return err
		}
		_, _, err := observe()
		return err
	}
	holders := make(map[string]*stock.Owner)
	sessions := make(map[string]*activationSession)
	permissions := make([]participantPermission, 0, 2)
	phase = "permission-bootstrap"
	for index, permission := range []PermissionPlan{plan.ReaderPermission, plan.PublisherPermission} {
		if index == 1 && plan.Role == "reader" {
			break
		}
		role, name := admission.AllocationUser, "reader"
		if index == 1 {
			role, name = admission.AllocationPublisher, "publisher"
		}
		if err := check(); err != nil {
			return phase, errors.Join(ErrUnavailable, err)
		}
		// This new composition cannot adopt another owner's token history by
		// hiding its marker beneath fresh child roots.
		if err := checkStockDirectory(plan.ApplicationTokenRoot); err != nil {
			return phase, err
		}
		root := filepath.Join(plan.ApplicationTokenRoot, name)
		holder, err := openParticipantStock(root, role, observe, check)
		if err != nil {
			return phase, errors.Join(ErrUnavailable, err)
		}
		holders[name] = holder
		defer func() {
			result = errors.Join(result, holder.Close())
		}()
		facts, _, err := observe()
		if err != nil {
			return phase, err
		}
		if (plan.ActivationRoot != "") != (facts.PermissionSignerKey != [32]byte{}) {
			return phase, errors.New("installed Permission mode differs from signed profile")
		}
		if plan.ActivationRoot != "" {
			if permission != (PermissionPlan{}) {
				return phase, errors.New("conflicting installed Permission inputs")
			}
			session, err := openActivationSession(ctx, plan.ActivationRoot, name)
			if err != nil {
				return phase, err
			}
			sessions[name] = session
			defer func() { result = errors.Join(result, session.close()) }()
			continue
		}
		grant := participantPermission{plan: permission, name: name, holder: holder}
		if _, err := grant.exchange(ctx, observe, preparationCheck, report); err != nil {
			return phase, err
		}
		permissions = append(permissions, grant)
	}
	// Wait supervises actual finite Source waves under its durable exposure and
	// backoff rules. It is not an idle substitute for a missing Service owner.
	if err := reader.Close(); err != nil {
		return phase, errors.Join(ErrUnavailable, err)
	}
	if publisher != nil {
		if err := publisher.Close(); err != nil {
			return phase, errors.Join(ErrUnavailable, err)
		}
	}
	checkReadiness := func() error {
		if plan.ActivationRoot == "" {
			return checkSelectedPermissions(ctx, observe, holders, plan.Role)
		}
		facts, _, err := observe()
		if err != nil || facts.PermissionSignerKey == [32]byte{} {
			return errors.Join(err, errActivation)
		}
		for _, session := range sessions {
			if err := session.check(ctx); err != nil {
				return err
			}
		}
		return ctx.Err()
	}
	var administrationFailure <-chan error
	{
		phase = "service-route"
		readerPlan := funding.Plan{EntryRoot: filepath.Join(plan.EntryStateRoot, "entry"), InteriorRoot: filepath.Join(plan.EntryStateRoot, "reader-interior"), Domain: 1}
		if s := sessions["reader"]; s != nil {
			readerPlan.Permission = s.obtain
		}
		routes, err := funding.OpenParents(readerPlan, authority)
		if err != nil {
			return phase, errors.Join(ErrUnavailable, err)
		}
		defer func() {
			cancel()
			result = errors.Join(result, routes.Close())
		}()
		var finish func(error)
		var completed chan error
		if line != nil {
			completed = make(chan error, 1)
			finish = func(err error) { completed <- err; cancel() }
		}
		readerOwner := endpointreader.New(endpointreader.Config{Line: line, Finish: finish, Local: owner, Principal: local.Grants[0].Principal,
			NetworkID: config.NetworkID, Authority: authority, Holder: holders["reader"], Check: ctx.Err, Plan: readerPlan, Parents: routes})
		if plan.Role == "" {
			phase = "administration-listener"
			publisherPlan := readerPlan
			if s := sessions["publisher"]; s != nil {
				publisherPlan.Permission = s.obtain
			}
			publisherPlan.Domain = 4
			publisherPlan.InteriorRoot = filepath.Join(plan.EntryStateRoot, "introduction-interior")
			publisherPlan.SourceInteriorRoot = filepath.Join(plan.EntryStateRoot, "publisher-source-interior")
			publisherPlan.ResponderInteriorRoot = filepath.Join(plan.EntryStateRoot, "responder-interior")
			var snapshotStorage *endpointpublisher.SnapshotStorage
			publisherOwner := endpointpublisher.New(endpointpublisher.Config{Context: ctx,
				Local: owner, Principal: local.Grants[1].Principal,
				Plan:  endpointpublisher.Plan{InstanceRoot: plan.ServiceInstanceRoot, Root: plan.PublicationRoot},
				Route: publisherPlan, Parents: routes, Authority: authority,
				Holder: holders["publisher"], Check: ctx.Err, Failed: cancel})
			defer func() {
				cancel()
				result = errors.Join(result, publisherOwner.Close())
				if snapshotStorage != nil {
					result = errors.Join(result, snapshotStorage.Close())
				}
			}()
			if err := ctx.Err(); err != nil {
				return phase, errors.Join(ErrUnavailable, err)
			}
			// An older declaration already grants a private writable publication
			// directory. Anonymous reserved files add no entries to its history.
			root, quota := plan.SnapshotRoot, plan.SnapshotQuotaBytes
			if root == "" {
				root, quota = plan.PublicationRoot, math.MaxInt64
			}
			snapshotStorage, err = endpointpublisher.OpenSnapshotStorage(ctx, root, quota)
			if err != nil {
				return phase, errors.Join(ErrUnavailable, err)
			}
			if err := checkReadiness(); err != nil {
				return phase, errors.Join(ErrUnavailable, err)
			}
			administrationServer, err := administration.Listen(plan.AdministrationSocket, publisherOwner,
				func(caller context.Context, size int64, receive func(context.Context, io.Writer) error) error {
					if err := publisherOwner.StageSnapshot(caller, snapshotStorage, size, receive); err != nil {
						return errors.Join(err, reportSnapshotFailure(ctx, caller, report, Progress{Phase: endpointpublisher.SnapshotFailureStage(err)}))
					}
					return nil
				})
			if err != nil {
				return phase, errors.Join(ErrUnavailable, err)
			}
			administrationFailure = administrationServer.Failed()
			defer func() {
				cancel()
				result = errors.Join(result, administrationServer.Close())
			}()
		}
		if err := ctx.Err(); err != nil {
			return phase, errors.Join(ErrUnavailable, err)
		}
		phase = "reader-listener"
		if err := checkReadiness(); err != nil {
			return phase, errors.Join(ErrUnavailable, err)
		}
		server, err := endpointserver.Listen(plan.ApplicationSocket, readerOwner)
		if err != nil {
			return phase, errors.Join(ErrUnavailable, err)
		}
		if err := ctx.Err(); err != nil {
			return phase, errors.Join(ErrUnavailable, err, server.Close())
		}
		// Renewal belongs to the same retained holders and has joined before
		// their journals, Network observations and original owners are closed.
		var renewal sync.WaitGroup
		for _, grant := range permissions {
			renewal.Go(func() { grant.renew(ctx, observe, ctx.Err, report) })
		}
		defer func() {
			cancel()
			renewal.Wait()
		}()
		startupMeasurement.End()
		err = runParticipant(ctx, cancel, network.Wait, owner.Failed(), server, administrationFailure)
		if line != nil {
			select {
			case outcome := <-completed:
				err = errors.Join(err, outcome, line.Context().Err())
			default:
				err = errors.Join(err, ErrUnavailable)
			}
		}
		return "running", err
	}
}

// Execution.Close reports its original physical cleanup failure. Tag it at the
// owning boundary even when its cause wraps the same cancellation as a request.
func withExecutionCleanup(result, cleanup error) error {
	if cleanup == nil {
		return result
	}
	return errors.Join(result, ErrUnavailable, cleanup)
}

// checkSelectedPermissions ties each original Stock owner to one freshly
// observed phase. A second observation rejects a change while checking roles;
// later Stock effects still perform their own independent authority checks.
func checkSelectedPermissions(ctx context.Context, observe func() (admission.AuthorityFacts, time.Time, error), holders map[string]*stock.Owner, role string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	profile, at, err := observe()
	if err != nil || at.IsZero() || profile.ValidateAt(at) != nil {
		return errors.Join(errors.New("permission admission authority unavailable"), err)
	}
	roles := []string{"reader"}
	if role != "reader" {
		roles = append(roles, "publisher")
	}
	for _, name := range roles {
		if err := holders[name].CheckPermission(ctx, profile, at); err != nil {
			return errors.Join(errors.New("selected permission unavailable: "+name), err)
		}
	}
	last, end, err := observe()
	if err != nil || last != profile || end.Before(at) || !end.Truncate(time.Hour).Equal(at.Truncate(time.Hour)) || last.ValidateAt(end) != nil {
		return errors.Join(errors.New("permission admission phase changed"), err)
	}
	return ctx.Err()
}

// A snapshot report belongs to both the participant and the Administration
// request. Join the local cancellation callback before returning to the owner.
func reportSnapshotFailure(participant, caller context.Context, report func(context.Context, Progress) error, progress Progress) error {
	if err := caller.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(participant)
	joined := make(chan struct{})
	stop := context.AfterFunc(caller, func() { defer close(joined); cancel() })
	defer func() {
		if !stop() {
			<-joined
		}
		cancel()
	}()
	return report(ctx, progress)
}

// runParticipant owns the opened Reader through its physical join. The caller
// then joins Administration, Publisher and the remaining owners in dependency order.
func runParticipant(ctx context.Context, cancel context.CancelFunc, waitNetwork func(context.Context) error, execution <-chan error, reader endpointserver.Server, administration <-chan error) (result error) {
	defer func() {
		cancel()
		result = errors.Join(result, reader.Close())
	}()
	network := make(chan error, 1)
	go func() { network <- waitNetwork(ctx) }()
	var failure error
	select {
	case err := <-network:
		if err != nil {
			return errors.Join(ErrUnavailable, err)
		}
		return nil
	case failure = <-execution:
	case failure = <-reader.Failed():
	case failure = <-administration:
	}
	cancel()
	return errors.Join(ErrUnavailable, failure, <-network)
}

func checkStockDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return errors.Join(ErrUnavailable, err)
	}
	entries, err := directory.ReadDir(3)
	for err == nil && len(entries) < 3 {
		var more []os.DirEntry
		more, err = directory.ReadDir(3 - len(entries))
		entries = append(entries, more...)
	}
	if err == io.EOF {
		err = nil
	}
	if err = errors.Join(err, directory.Close()); err != nil {
		return errors.Join(ErrUnavailable, err)
	}
	if len(entries) > 2 {
		return errors.New("foreign token history")
	}
	for _, entry := range entries {
		if (entry.Name() != "reader" && entry.Name() != "publisher") || !entry.IsDir() {
			return errors.New("foreign token history")
		}
	}
	return nil
}

// openParticipantStock cannot reconstruct a lost role directory or journal.
// Only explicit first preparation may create these histories.
func openParticipantStock(root string, role admission.AllocationRole, observe func() (admission.AuthorityFacts, time.Time, error), check func() error) (*stock.Owner, error) {
	if checkErr := check(); checkErr != nil {
		return nil, checkErr
	}
	return stock.OpenRetained(root, role, observe)
}
