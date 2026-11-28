//go:build linux || darwin

package infrastructure

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"flag"
	"github.com/dianabuilds/ardents-network/internal/platform/artifacts"
	"io"
	"net"
	"strconv"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
)

// The public declaration has one initial Node Record purpose. It contains no
// key path, role assignment, custom message or accepting State projection.
type nodeRecordPlan struct {
	Schema    string    `json:"schema"`
	Reference time.Time `json:"reference_time"`
	Network   string    `json:"network_id"`
	Node      string    `json:"node_id"`
	PublicKey string    `json:"node_public_key"`
	Family    string    `json:"family"`
	Endpoint  string    `json:"endpoint"`
	// Carrier names one selected Carrier. It is absent for the default TCP/TLS,
	// so every existing plan keeps its exact bytes.
	Carrier  string    `json:"carrier,omitempty"`
	From     time.Time `json:"valid_from"`
	Until    time.Time `json:"valid_until"`
	Capacity uint16    `json:"capacity"`
}

func (p nodeRecordPlan) current(role nodeProvisioningRole, now time.Time) error {
	if !role.valid() || p.Schema != role.schema("node-record-plan") || p.Reference.IsZero() || p.Reference.Location() != time.UTC || p.From.Location() != time.UTC || p.Until.Location() != time.UTC || p.Reference.Nanosecond() != 0 || p.Reference.Before(now.Add(-5*time.Minute)) || p.Reference.After(now.Add(time.Minute)) || p.Reference.Before(p.From) || !p.Reference.Before(p.Until) || now.Before(p.From) || !now.Before(p.Until) || p.Until.Sub(p.From) > 7*24*time.Hour {
		return artifacts.ErrInput
	}
	return nil
}

func (p nodeRecordPlan) prepare(role nodeProvisioningRole, now time.Time) ([]byte, error) {
	if err := p.current(role, now); err != nil {
		return nil, err
	}
	host, port, err := net.SplitHostPort(p.Endpoint)
	number, portErr := strconv.ParseUint(port, 10, 16)
	ip := net.ParseIP(host)
	if err != nil || portErr != nil || number < 1024 || ip == nil || net.JoinHostPort(ip.String(), strconv.FormatUint(number, 10)) != p.Endpoint {
		return nil, artifacts.ErrInput
	}
	network, err := controlPublic32(p.Network)
	if err != nil {
		return nil, err
	}
	node, err := controlPublic32(p.Node)
	if err != nil {
		return nil, err
	}
	public, err := controlPublic32(p.PublicKey)
	if err != nil {
		return nil, err
	}
	carrier := epoch.CarrierClosedTCP
	if p.Carrier != "" {
		carrier = p.Carrier
	}
	return epoch.PrepareInitialClosedRecord(epoch.InitialClosedRecord{NetworkID: network, NodeID: node, PublicKey: ed25519.PublicKey(public[:]), Family: p.Family, Endpoint: p.Endpoint, ValidFrom: p.From, ValidUntil: p.Until, Capacity: p.Capacity, Carrier: carrier})
}

func nodeRecordArguments(role nodeProvisioningRole, args []string, now time.Time) (nodeRecordPlan, string, error) {
	p := nodeRecordPlan{Schema: role.schema("node-record-plan"), Reference: now.UTC().Truncate(time.Second)}
	if len(args) > 22 {
		return p, "", artifacts.ErrInput
	}
	flags := flag.NewFlagSet(string(role)+" prepare-node-record", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var from, until, output, carrier string
	var capacity uint
	flags.StringVar(&p.Network, "network-id", "", "explicit Network ID")
	flags.StringVar(&p.Node, "node-id", "", "explicit distinct Node identity")
	flags.StringVar(&p.PublicKey, "node-key", "", "reviewed Node public key")
	flags.StringVar(&p.Family, "family", "", "declared effective operator family")
	flags.StringVar(&p.Endpoint, "endpoint", "", "declared literal Carrier endpoint")
	flags.StringVar(&carrier, "carrier", "", "selected Carrier profile; absent means ardents-carrier-tcp-tls-v2")
	flags.StringVar(&from, "valid-from", "", "whole-second RFC3339 interval start")
	flags.StringVar(&until, "valid-until", "", "whole-second RFC3339 interval end")
	flags.UintVar(&capacity, "capacity", 0, "closed Record capacity, 1..1024")
	flags.StringVar(&output, "output", "", "fresh public preparation directory")
	parsed := flags.Parse(args)
	// The Carrier is the one optional flag; an empty value is not a selection.
	given := flags.NFlag()
	if parsed != nil || flags.NArg() != 0 || (given != 9 && given != 10) || (given == 10 && carrier == "") || !artifacts.UniqueOptions(args, "") || !artifacts.AbsolutePath(output) || capacity < 1 || capacity > 1024 {
		return p, "", artifacts.ErrInput
	}
	p.Carrier = carrier
	p.Capacity = uint16(capacity)
	var err error
	p.From, err = time.Parse(time.RFC3339, from)
	if err != nil || p.From.Format(time.RFC3339) != from {
		return p, "", artifacts.ErrInput
	}
	p.Until, err = time.Parse(time.RFC3339, until)
	if err != nil || p.Until.Format(time.RFC3339) != until {
		return p, "", artifacts.ErrInput
	}
	if _, err := p.prepare(role, now); err != nil {
		return p, "", err
	}
	return p, output, nil
}

func decodeNodeRecordPlan(role nodeProvisioningRole, raw []byte, now time.Time) (nodeRecordPlan, []byte, error) {
	var p nodeRecordPlan
	if len(raw) == 0 || len(raw) > 16<<10 || json.Unmarshal(raw, &p) != nil {
		return p, nil, artifacts.ErrInput
	}
	canonical, err := json.Marshal(p)
	if err != nil || !bytes.Equal(raw, append(canonical, '\n')) {
		return p, nil, artifacts.ErrInput
	}
	prepared, err := p.prepare(role, now)
	return p, prepared, err
}
