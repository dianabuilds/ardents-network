package launch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/enrollment"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source/serving"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source/servingdeclaration"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/internal/domain/release"
	"github.com/dianabuilds/ardents-network/internal/domain/release/infrastructure"
	"github.com/dianabuilds/ardents-network/internal/encoding/strictjson"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
	"github.com/dianabuilds/ardents-network/internal/host/process/account"
	"github.com/dianabuilds/ardents-network/internal/host/systemd"
)

type Operation uint8

const (
	RenderUnit Operation = iota + 1
	InitializeTrust
	CheckStart
)

// RetainedDeclaration is the exact declaration borrowed from PlatformInputs.
type RetainedDeclaration struct {
	files       *artifacts.PlatformInputs
	path        string
	raw         []byte
	declaration Declaration
}

// ReadDeclaration retains the original root-controlled declaration.
func ReadDeclaration(files *artifacts.PlatformInputs, path string) (RetainedDeclaration, error) {
	if files == nil || !below("/etc/ardents", path) {
		return RetainedDeclaration{}, ErrInput
	}
	raw, err := files.Read(path, 16<<10, false)
	if err != nil {
		return RetainedDeclaration{}, err
	}
	var declaration Declaration
	if strictjson.DecodeObject(raw, &declaration) != nil {
		return RetainedDeclaration{}, ErrInput
	}
	return RetainedDeclaration{files: files, path: path, raw: raw, declaration: declaration}, nil
}

// Role selects the fixed Endpoint or infrastructure consumer.
func (input RetainedDeclaration) Role() string { return input.declaration.Role }

// Bytes borrows the exact declaration for the selected Endpoint consumer.
func (input RetainedDeclaration) Bytes() []byte { return input.raw }

// VerifyAndClose consumes the original platform inputs. The final time
// check includes closure of the verifier, Source inspection and files.
func (input RetainedDeclaration) VerifyAndClose(ctx context.Context, operation Operation, expectedPin string, emit func([]byte) error) (result error) {
	if input.files == nil {
		return ErrInput
	}
	files, path, raw, decl := input.files, input.path, input.raw, input.declaration
	var started time.Time
	var authorization infrastructure.RuntimeAuthorization
	defer func() {
		result = finishLaunch(result, files, operation == RenderUnit, authorization, started)
	}()
	if operation < RenderUnit || operation > CheckStart || (operation == RenderUnit && emit == nil) {
		return ErrInput
	}
	if !valid(decl) {
		return ErrInput
	}
	pin := digest(raw)
	if operation == CheckStart && expectedPin != pin {
		return ErrInput
	}
	planLimit, credentialLimit := int64(64<<10), int64(64<<10)
	if decl.Role != "source" {
		// Node's role command and credential owner enforce these exact bounds.
		// Source has a separately owned declaration and credential profile.
		planLimit, credentialLimit = 16<<10, 8<<10
	}
	plan, err := files.Read(decl.Configuration, planLimit, false)
	if err != nil || digest(plan) != decl.ConfigSHA256 {
		return ErrInput
	}
	roots, err := writableRoots(decl.Role, plan)
	if err != nil || !equalRoots(roots, decl.WritableRoots) {
		return ErrInput
	}
	names, err := credentialPaths(decl.Role, plan)
	if err != nil || len(names) != len(decl.Inputs) {
		return ErrInput
	}
	var nodeUID, nodeGID uint32
	if decl.Role != "source" && operation == CheckStart {
		nodeUID, nodeGID, err = readPlatformAccount(files, systemd.InfrastructureAccount(decl.Role))
		if err != nil {
			return err
		}
	}
	for index, name := range names {
		var raw []byte
		nodeTLSKey := decl.Role != "source" && index == 1
		delegatedSeed := decl.Role == "authorization" && index == 3
		if nodeTLSKey || delegatedSeed {
			raw, err = files.ReadNodeRuntimeKey(name, credentialLimit, systemd.InfrastructureAccount(decl.Role), nodeUID, nodeGID, operation != CheckStart)
		} else {
			raw, err = files.ReadRuntime(name, credentialLimit, index == 1, systemd.InfrastructureAccount(decl.Role))
		}
		if err != nil || digest(raw) != decl.Inputs[name] {
			return ErrInput
		}
	}
	unit := decl.unit(path, pin).Render()
	if operation == RenderUnit {
		if err := files.Check(ctx); err != nil {
			return err
		}
		return emit(unit)
	}
	// Runtime users cannot rename a retained trust root or private distribution
	// through a writable ancestor. The verifier still owns the root and floors;
	// these are independent read-only ancestor observations, not its lease.
	if err := files.RetainDirectory(filepath.Dir(decl.ReleaseRoot)); err != nil {
		return err
	}
	if err := files.RetainDirectory(decl.Distribution); err != nil {
		return err
	}

	var inventory interface {
		File(string) ([]byte, bool)
		Facts() (enrollment.InfrastructureFacts, bool)
	}
	var b enrollment.InfrastructureBundle
	var c enrollment.InfrastructureCandidate
	if operation == InitializeTrust {
		b, err = enrollment.VerifyInfrastructure(ctx, decl.Distribution, expectedPin)
		inventory = b
	} else {
		c, err = enrollment.ReadInfrastructureCandidate(ctx, decl.Distribution)
		inventory = c
	}
	if err != nil {
		return err
	}
	facts, ok := inventory.Facts()
	if !ok || facts.Invocation != decl.Role {
		return ErrInput
	}
	program, _ := inventory.File(infrastructure.ProgramName)
	template, _ := inventory.File("ardents-" + decl.Role + ".service")
	if !bytes.Equal(template, []byte(systemd.InfrastructureTemplate())) {
		return ErrInput
	}
	actual, err := files.Read(decl.Program, 64<<20, true)
	if err != nil || !bytes.Equal(actual, program) {
		return ErrInput
	}
	// The privileged precheck itself must be the original private enrolled
	// executable. The public runtime copy is independently compared above.
	if err := artifacts.CheckRunningExecutable(filepath.Join(decl.Distribution, infrastructure.ProgramName), program); err != nil {
		return err
	}
	var sourceInspection state.SourceInspection
	var sourceUID, sourceGID uint32
	if decl.Role == "source" && operation == CheckStart {
		// The exact root-controlled plan is reused below and remains under the
		// existing file owner. This inspection creates no State or producer.
		defer func() { result = errors.Join(result, sourceInspection.Close()) }()
	}
	if operation == CheckStart {
		uid, gid, err := readPlatformAccount(files, systemd.InfrastructureAccount(decl.Role))
		if err != nil {
			return err
		}
		if decl.Role != "source" && (uid != nodeUID || gid != nodeGID) {
			return ErrInput
		}
		installed, err := files.Read("/etc/systemd/system/ardents-"+decl.Role+".service", 64<<10, false)
		if err != nil || !bytes.Equal(installed, unit) {
			return ErrInput
		}
		if err := decl.unit(path, pin).ObservePrestart(ctx); err != nil {
			return err
		}
		if decl.Role == "source" {
			sourceUID, sourceGID = uid, gid
			config, err := sourceInspectionConfig(plan)
			if err != nil {
				return err
			}
			sourceInspection, err = state.OpenSourceInspection(ctx, config)
			if err != nil {
				return err
			}
			if err := sourceInspection.Check(ctx, plan, sourceUID, sourceGID); err != nil {
				return err
			}
		}
	}
	root, _ := inventory.File("root.json")
	ts, _ := inventory.File("timestamp.json")
	snapshot, _ := inventory.File("snapshot.json")
	targets, _ := inventory.File("targets.json")
	metadata, err := release.StaticMetadataFiles(root, ts, snapshot, targets)
	if err != nil {
		return err
	}
	started = time.Now()
	in := release.Inputs{RootBytes: root, Files: metadata, Artifact: program, TargetPath: infrastructure.ProgramTarget, Local: release.LocalEnvironment{Environment: decl.Environment, Network: decl.Network, Platform: "linux-amd64", Architecture: "amd64", RefTime: started.UTC()}}
	var verifier *release.Verifier
	if operation == InitializeTrust {
		verifier, err = release.Open(decl.ReleaseRoot)
	} else {
		verifier, err = release.OpenRetained(decl.ReleaseRoot)
	}
	if err != nil {
		return err
	}
	if operation == InitializeTrust {
		authorization, err = infrastructure.AuthenticateRuntimeInitial(ctx, verifier, b, in)
	} else {
		authorization, err = infrastructure.AuthenticateRuntimeCandidate(ctx, verifier, c, in)
	}
	if err == nil {
		err = authorization.Check(ctx, verifier)
	}
	if err == nil {
		err = checkLaunchTime(authorization, started, time.Now())
	}
	if err == nil {
		err = files.Check(ctx)
	}
	if err == nil && operation == CheckStart {
		err = decl.unit(path, pin).ObservePrestart(ctx)
	}
	if err == nil && decl.Role == "source" && operation == CheckStart {
		err = sourceInspection.Check(ctx, plan, sourceUID, sourceGID)
	}
	// Returning success from ExecStartPre happens only after the genuine
	// verifier and every original file observer physically close successfully.
	return errors.Join(err, verifier.Close())
}

func sourceInspectionConfig(raw []byte) (state.Config, error) {
	plan, err := servingdeclaration.DecodeServingDeclaration(raw)
	if err != nil || !serving.ValidDeclaration(plan) {
		return state.Config{}, ErrInput
	}
	config, err := (*state.AuthorityDeclaration)(plan.Network).Config()
	if err != nil {
		return state.Config{}, err
	}
	config.LocalRoleStateRoot = plan.ParticipationRoot
	return config, nil
}

func readPlatformAccount(files *artifacts.PlatformInputs, name string) (uint32, uint32, error) {
	passwd, group, err := files.ReadAccountFiles()
	if err != nil {
		return 0, 0, err
	}
	uid, gid, ok := account.DedicatedIDs(passwd, group, name)
	if !ok {
		return 0, 0, ErrInput
	}
	return uid, gid, nil
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
