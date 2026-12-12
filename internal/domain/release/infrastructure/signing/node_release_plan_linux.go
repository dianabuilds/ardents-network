package signing

import (
	"bytes"
	"debug/buildinfo"
	"debug/elf"
	"encoding/json"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/release/infrastructure"
	"github.com/dianabuilds/ardents-network/internal/encoding/strictjson"
	artifactio "github.com/dianabuilds/ardents-network/internal/host/artifacts"
	"github.com/dianabuilds/ardents-network/internal/host/systemd"
)

// Roles select only their existing Release plan namespace and immutable target.
// The Source timestamp operation has separate effects and stays outside this set.
type nodeReleaseRole string

const (
	forwardingReleaseRole    nodeReleaseRole = "forwarding"
	joinReleaseRole          nodeReleaseRole = "join"
	authorizationReleaseRole nodeReleaseRole = "authorization"
	descriptorReleaseRole    nodeReleaseRole = "descriptor"
)

type nodeReleaseArtifacts struct {
	descriptor string
	template   string
	target     string
}

func (r nodeReleaseRole) artifacts() (nodeReleaseArtifacts, bool) {
	switch r {
	case forwardingReleaseRole:
		return nodeReleaseArtifacts{infrastructure.ForwardingDescriptorName, infrastructure.ForwardingTemplateName, infrastructure.ForwardingGenerationTarget}, true
	case joinReleaseRole:
		return nodeReleaseArtifacts{infrastructure.JoinDescriptorName, infrastructure.JoinTemplateName, infrastructure.JoinGenerationTarget}, true
	case authorizationReleaseRole:
		return nodeReleaseArtifacts{infrastructure.AuthorizationDescriptorName, infrastructure.AuthorizationTemplateName, infrastructure.AuthorizationGenerationTarget}, true
	case descriptorReleaseRole:
		return nodeReleaseArtifacts{infrastructure.DescriptorArtifactName, infrastructure.DescriptorTemplateName, infrastructure.DescriptorGenerationTarget}, true
	default:
		return nodeReleaseArtifacts{}, false
	}
}

func (r nodeReleaseRole) schema(purpose nodeReleasePurpose) string {
	if _, ok := r.artifacts(); !ok {
		return ""
	}
	switch purpose {
	case nodeReleaseInitial:
		return "ardents-" + string(r) + "-initial-release-plan-v1"
	case nodeReleaseForward:
		return "ardents-" + string(r) + "-forward-release-plan-v1"
	default:
		return ""
	}
}

type fixedNodeReleasePlan struct {
	Schema           string          `json:"schema"`
	Network          string          `json:"network"`
	Reference        time.Time       `json:"reference_time"`
	Expires          time.Time       `json:"expires"`
	Program          string          `json:"program"`
	Descriptor       string          `json:"descriptor"`
	Template         string          `json:"template"`
	ProgramCustom    json.RawMessage `json:"program_custom"`
	GenerationCustom json.RawMessage `json:"generation_custom"`
}

type nodeReleasePurpose uint8

const (
	nodeReleaseInitial nodeReleasePurpose = iota
	nodeReleaseForward
)

func decodeNodeReleasePlan(role nodeReleaseRole, raw []byte, now time.Time, purpose nodeReleasePurpose) (fixedNodeReleasePlan, error) {
	var p fixedNodeReleasePlan
	schema := role.schema(purpose)
	if schema == "" {
		return p, artifactio.ErrInput
	}
	if len(raw) == 0 || len(raw) > 1<<20 || strictjson.DecodeDeclaration(raw, &p, "schema", "network", "reference_time", "expires", "program", "descriptor", "template", "program_custom", "generation_custom") != nil || p.Schema != schema || p.Network == "" || p.Reference.IsZero() || !p.Expires.After(now) || !p.Expires.After(p.Reference) || p.Expires.Sub(p.Reference) > 7*24*time.Hour || p.Reference.Before(now.Add(-5*time.Minute)) || p.Reference.After(now.Add(time.Minute)) {
		return p, artifactio.ErrInput
	}
	for _, path := range []string{p.Program, p.Descriptor, p.Template} {
		if !artifactio.AbsolutePath(path) {
			return fixedNodeReleasePlan{}, artifactio.ErrInput
		}
	}
	return p, nil
}
func validateNodeReleaseResources(role nodeReleaseRole, plan fixedNodeReleasePlan, program, descriptor, template []byte) (int64, error) {
	d, err := infrastructure.ValidateRuntimeResources(string(role), descriptor, program, template)
	initial := plan.Schema == role.schema(nodeReleaseInitial)
	forward := plan.Schema == role.schema(nodeReleaseForward)
	if err != nil || !initial && !forward || initial && d.ReleaseVersion != 1 || forward && d.ReleaseVersion <= 1 || !bytes.Equal(template, []byte(systemd.InfrastructureTemplate())) {
		return 0, errors.Join(artifactio.ErrInput, err)
	}
	info, err := buildinfo.Read(bytes.NewReader(program))
	if err != nil || info.Path != "github.com/dianabuilds/ardents-network/cmd/ardents-next" {
		return 0, errors.Join(artifactio.ErrInput, err)
	}
	settings := map[string]string{}
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if settings["GOOS"] != "linux" || settings["GOARCH"] != "amd64" || settings["CGO_ENABLED"] != "0" {
		return 0, artifactio.ErrInput
	}
	image, err := elf.NewFile(bytes.NewReader(program))
	if err != nil {
		return 0, err
	}
	if image.Class != elf.ELFCLASS64 || image.Machine != elf.EM_X86_64 {
		return 0, errors.Join(artifactio.ErrInput, image.Close())
	}
	for _, header := range image.Progs {
		if header.Type == elf.PT_INTERP {
			return 0, errors.Join(artifactio.ErrInput, image.Close())
		}
	}
	if err := image.Close(); err != nil {
		return 0, err
	}
	var common [2][]byte
	for i, raw := range []json.RawMessage{plan.ProgramCustom, plan.GenerationCustom} {
		var identity struct {
			Release string `json:"release_identity"`
			Version int64  `json:"release_version"`
		}
		if json.Unmarshal(raw, &identity) != nil || identity.Release != d.ReleaseIdentity || identity.Version != d.ReleaseVersion {
			return 0, artifactio.ErrInput
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || fields == nil {
			return 0, artifactio.ErrInput
		}
		delete(fields, "builder_attestations")
		var err error
		common[i], err = json.Marshal(fields)
		if err != nil {
			return 0, err
		}
	}
	if !bytes.Equal(common[0], common[1]) {
		return 0, artifactio.ErrInput
	}
	return d.ReleaseVersion, nil
}
