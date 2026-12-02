package signing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	artifactio "github.com/dianabuilds/ardents-network/internal/host/artifacts"
	"io"
	"math"
	"path/filepath"
	"slices"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/enrollment"
	"github.com/dianabuilds/ardents-network/internal/domain/release"
	"github.com/dianabuilds/ardents-network/internal/domain/release/infrastructure"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

// This finite public predecessor is held by preparation's original file
// custody. It is neither the installation's trust history nor an authorization.
// Release authenticates both generations through its own diagnostic verifier.
type sourceReleasePredecessor struct {
	files                                             map[string][]byte
	root                                              *metadata.Metadata[metadata.RootType]
	timestampVersion, snapshotVersion, targetsVersion int64
	check                                             func() error
	candidate                                         enrollment.InfrastructureCandidate
}

func readSourceReleasePredecessor(ctx context.Context, inputs *artifactio.Inputs, path string, plan sourceReleasePlan, candidate []byte) (*sourceReleasePredecessor, error) {
	directory, err := inputs.Directory(path)
	if err != nil {
		return nil, err
	}
	names := []string{infrastructure.ProgramName, infrastructure.TemplateName, infrastructure.DescriptorName, "infrastructure-enrollment.json", "root.json", "timestamp.json", "snapshot.json", "targets.json"}
	check := func() error {
		if _, err := directory.Descriptor().Seek(0, io.SeekStart); err != nil {
			return err
		}
		found, err := directory.Descriptor().Readdirnames(len(names) + 1)
		if err != nil && err != io.EOF || len(found) != len(names) {
			return artifactio.ErrInput
		}
		for _, name := range found {
			if !slices.Contains(names, name) {
				return artifactio.ErrInput
			}
		}
		return nil
	}
	if err := check(); err != nil {
		return nil, err
	}
	p := &sourceReleasePredecessor{files: map[string][]byte{}, check: check}
	p.candidate, err = enrollment.ReadInfrastructureCandidate(ctx, path)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		limit := int64(1 << 20)
		if name == infrastructure.ProgramName {
			limit = 64 << 20
		}
		p.files[name], err = inputs.Read(filepath.Join(path, name), limit)
		if err != nil {
			return nil, err
		}
	}
	previous, err := infrastructure.ValidateResources(p.files[infrastructure.DescriptorName], p.files[infrastructure.ProgramName], p.files[infrastructure.TemplateName])
	if err != nil {
		return nil, err
	}
	if plan.Schema == "ardents-source-timestamp-release-plan-v1" {
		if !bytes.Equal(candidate, p.files[infrastructure.DescriptorName]) {
			return nil, artifactio.ErrInput
		}
	} else {
		next, err := infrastructure.DecodeDescriptor(candidate)
		if plan.Schema != "ardents-source-forward-release-plan-v1" || err != nil || next.ReleaseVersion <= previous.ReleaseVersion {
			return nil, errors.Join(artifactio.ErrInput, err)
		}
	}
	p.root, err = metadata.Root().FromBytes(p.files["root.json"])
	if err != nil {
		return nil, err
	}
	for name, destination := range map[string]*int64{"timestamp.json": &p.timestampVersion, "snapshot.json": &p.snapshotVersion, "targets.json": &p.targetsVersion} {
		var version struct {
			Signed struct {
				Version int64 `json:"version"`
			} `json:"signed"`
		}
		// The ordinary Release verifier below authenticates the entire metadata,
		// including duplicate-field and closed-role constraints. This projection
		// only bounds arithmetic before constructing the new fixed-purpose set.
		if err := json.Unmarshal(p.files[name], &version); err != nil {
			return nil, err
		}
		if version.Signed.Version < 1 || version.Signed.Version == math.MaxInt64 && (plan.Schema != "ardents-source-timestamp-release-plan-v1" || name == "timestamp.json") {
			return nil, artifactio.ErrInput
		}
		*destination = version.Signed.Version
	}
	return p, errors.Join(check(), inputs.CheckRootOwned(), p.candidate.Check())
}

// Exact retained resources and custom declarations, rather than an equal version
// or detached identifier, delimit timestamp refresh. The original diagnostic
// verifier still authenticates both targets before any signature is produced.
func (p *sourceReleasePredecessor) checkTimestampResources(plan sourceReleasePlan, artifacts [3][]byte) error {
	for i, name := range []string{infrastructure.ProgramName, infrastructure.DescriptorName, infrastructure.TemplateName} {
		if !bytes.Equal(artifacts[i], p.files[name]) {
			return artifactio.ErrInput
		}
	}
	targets, err := metadata.Targets().FromBytes(p.files["targets.json"])
	if err != nil || len(targets.Signed.Targets) != 2 {
		return errors.Join(artifactio.ErrInput, err)
	}
	snapshot, err := metadata.Snapshot().FromBytes(p.files["snapshot.json"])
	if err != nil {
		return err
	}
	if plan.Expires.After(p.root.Signed.Expires) || plan.Expires.After(targets.Signed.Expires) || plan.Expires.After(snapshot.Signed.Expires) {
		return artifactio.ErrInput
	}
	for i, name := range []string{infrastructure.ProgramTarget, infrastructure.GenerationTarget} {
		target := targets.Signed.Targets[name]
		if target == nil || target.Custom == nil {
			return artifactio.ErrInput
		}
		requested := []json.RawMessage{plan.ProgramCustom, plan.GenerationCustom}[i]
		var original, proposed bytes.Buffer
		if json.Compact(&original, *target.Custom) != nil || json.Compact(&proposed, requested) != nil || !bytes.Equal(original.Bytes(), proposed.Bytes()) {
			return artifactio.ErrInput
		}
	}
	return nil
}

func (p *sourceReleasePredecessor) matchKeys(ids []string) error {
	if len(p.root.Signed.Keys) != 5 || len(p.root.Signed.Roles) != len(metadata.TOP_LEVEL_ROLE_NAMES) {
		return artifactio.ErrInput
	}
	for _, id := range ids {
		if p.root.Signed.Keys[id] == nil {
			return artifactio.ErrInput
		}
	}
	for _, name := range metadata.TOP_LEVEL_ROLE_NAMES {
		role := p.root.Signed.Roles[name]
		if role == nil || role.Threshold != 3 || len(role.KeyIDs) != len(ids) {
			return artifactio.ErrInput
		}
		for _, id := range ids {
			if !slices.Contains(role.KeyIDs, id) {
				return artifactio.ErrInput
			}
		}
	}
	return nil
}

// The first authenticated program establishes the four diagnostic metadata
// floors. The subsequent candidate check authenticates both target byte images
// together under those floors before any successor signature.
func predecessorProgram(ctx context.Context, v *release.Verifier, original map[string][]byte, network string, reference time.Time) (release.Inputs, error) {
	files, err := release.StaticMetadataFiles(original["root.json"], original["timestamp.json"], original["snapshot.json"], original["targets.json"])
	if err != nil {
		return release.Inputs{}, err
	}
	in := release.Inputs{
		RootBytes: original["root.json"], Files: files, TargetPath: infrastructure.ProgramTarget, Artifact: original[infrastructure.ProgramName],
		Local: release.LocalEnvironment{Platform: "linux-amd64", Architecture: "amd64", Environment: "alpha", Network: network, RefTime: reference},
	}
	decision := v.Evaluate(ctx, in)
	if _, ok := decision.Authorization(); !ok {
		return release.Inputs{}, errors.Join(artifactio.ErrInput, decision.Err())
	}
	return in, nil
}

func (p *sourceReleasePredecessor) authenticate(ctx context.Context, v *release.Verifier, plan sourceReleasePlan) error {
	in, err := predecessorProgram(ctx, v, p.files, plan.Network, plan.Reference)
	if err != nil {
		return err
	}
	a, err := infrastructure.AuthenticateCandidate(ctx, v, p.candidate, in)
	if err != nil {
		return err
	}
	return a.Check(ctx, v)
}
