package hosting

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

const managedSchema = "ardents-hosting-managed-pair-v1"

// LinePlan counts a packet once at egress. The provider bills the same
// bytes again at ingress. Each consumer owns a disjoint work allowance.
type LinePlan struct {
	Root     string   `json:"root"`
	Policy   Policy   `json:"policy"`
	Work     []uint64 `json:"work"`
	Terminal uint64   `json:"terminal"`
}

type lineBinding struct {
	Schema     string
	Line       uint64
	Generation uint32
	Policy     Policy
	Opening    counters.Reading
	Work       uint64
	Terminal   uint64
}

type lineRecord struct {
	Binding     lineBinding
	Observed    time.Time
	Reading     counters.Reading
	Used        uint64
	Reserved    uint64
	Admitted    uint64
	Interrupted bool
	Frozen      bool
	Retired     bool
}

// LineReceipt reports only committed accounting, never access to capacity.
type LineReceipt struct {
	Generation      uint32
	Used, Reserved  uint64
	Pending, Unused uint64
	Interrupted     bool
	Frozen          bool
	Retired         bool
}

func (r lineRecord) receipt() LineReceipt {
	out := LineReceipt{Generation: r.Binding.Generation, Used: r.Used, Reserved: r.Reserved, Retired: r.Retired, Interrupted: r.Interrupted, Frozen: r.Frozen}
	if r.Frozen && !r.Retired {
		out.Pending = 2*r.Admitted - (r.Used - r.Binding.Policy.InitialUsedBytes)
		out.Unused = r.Reserved - 2*r.Admitted
	}
	return out
}

func (p LinePlan) bounds() (uint64, error) {
	limit, err := p.Policy.limit()
	if err != nil || p.Policy.Directions != "tx+rx" || !slices.Equal(p.Policy.Interfaces, []string{"edge0", "edge1"}) ||
		!pathsyntax.IsCleanAbsolute(p.Root) || len(p.Work) == 0 || len(p.Work) > 64 || p.Terminal == 0 {
		return 0, ErrInvalid
	}
	remaining := (limit - p.Policy.InitialUsedBytes) / 2
	if p.Terminal > remaining {
		return 0, ErrCapacity
	}
	remaining -= p.Terminal
	var work uint64
	for _, v := range p.Work {
		if v == 0 || v > remaining {
			return 0, ErrCapacity
		}
		remaining -= v
		work += v
	}
	if limit-p.Policy.InitialUsedBytes-2*(work+p.Terminal) <= p.Policy.LowWatermarkBytes {
		return 0, ErrCapacity
	}
	return work, nil
}

func (b lineBinding) pin() ([]byte, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	return []byte(hex.EncodeToString(digest[:])), nil
}

func (r lineRecord) check() error {
	b := r.Binding
	p := b.Policy
	limit, err := p.limit()
	if err != nil || b.Schema != managedSchema || b.Line == 0 || b.Generation == 0 || b.Work == 0 || b.Terminal == 0 ||
		p.Directions != "tx+rx" || !slices.Equal(p.Interfaces, []string{"edge0", "edge1"}) ||
		b.Work > math.MaxUint64/2 || b.Terminal > math.MaxUint64/2-b.Work ||
		len(b.Opening.Interfaces) != 2 || b.Opening.Interfaces[0].Index == b.Opening.Interfaces[1].Index ||
		r.Observed.Before(p.Start) || !r.Observed.Before(p.End) {
		return ErrUnavailable
	}
	for i, v := range b.Opening.Interfaces {
		if v.Name != p.Interfaces[i] || v.Index == 0 {
			return ErrUnavailable
		}
	}
	held := 2 * (b.Work + b.Terminal)
	if held > limit-p.InitialUsedBytes || limit-p.InitialUsedBytes-held <= p.LowWatermarkBytes {
		return ErrCapacity
	}
	s := hostingState{Policy: p, Reading: b.Opening, Used: p.InitialUsedBytes, Observed: p.Start}
	if s.observe(r.Reading, r.Observed) != nil || s.Used != r.Used || r.Admitted > held/2 || s.Used-p.InitialUsedBytes > held {
		return ErrUnavailable
	}
	if r.Interrupted {
		if r.Retired || r.Frozen || r.Admitted != 0 || r.Reserved != held {
			return ErrUnavailable
		}
		return nil
	}
	if s.Used-p.InitialUsedBytes > 2*r.Admitted {
		return ErrUnavailable
	}
	if !r.Frozen && (r.Retired || r.Admitted != 0) {
		return ErrUnavailable
	}
	if !r.Retired {
		if r.Reserved != held || r.Admitted > b.Work {
			return ErrUnavailable
		}
		return nil
	}
	if r.Reserved != 0 || s.Used-p.InitialUsedBytes != 2*r.Admitted {
		return ErrUnavailable
	}
	a, c := b.Opening.Interfaces, r.Reading.Interfaces
	if c[0].Tx-a[0].Tx != c[1].Rx-a[1].Rx || c[1].Tx-a[1].Tx != c[0].Rx-a[0].Rx {
		return ErrUnavailable
	}
	return nil
}

func (j periodJournal) readLine() (lineRecord, error) {
	var r lineRecord
	if _, err := j.root.Lstat(periodPendingFile); !errors.Is(err, os.ErrNotExist) {
		return r, ErrUncertain
	}
	if !j.currentDirectory() || j.syncDirectory() != nil {
		return r, ErrUncertain
	}
	body, err := readHostingFile(j.root, periodStateFile, maxPeriodStateBytes)
	if err != nil {
		return r, err
	}
	var envelope struct {
		State  json.RawMessage `json:"state"`
		SHA256 string          `json:"sha256"`
	}
	if decodeHostingCanonical(body, &envelope) != nil {
		return r, ErrUnavailable
	}
	digest := sha256.Sum256(envelope.State)
	if envelope.SHA256 != hex.EncodeToString(digest[:]) || decodeHostingCanonical(envelope.State, &r) != nil || r.check() != nil {
		return lineRecord{}, ErrUnavailable
	}
	want, err := r.Binding.pin()
	if err != nil {
		return lineRecord{}, err
	}
	pin, err := readHostingFile(j.root, periodPolicyPinFile, periodPolicyPinBytes)
	if err != nil || !bytes.Equal(pin, want) {
		return lineRecord{}, ErrUnavailable
	}
	return r, nil
}

// InspectLine never creates, adopts, releases or resumes a generation.
func InspectLine(ctx context.Context, path string) (out LineReceipt, err error) {
	if ctx == nil || ctx.Err() != nil {
		return out, ErrInvalid
	}
	root, err := openHostingRoot(path)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	lease, err := acquireHostingLease(ctx, root)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, lease.close()) }()
	r, err := (periodJournal{root: root, syncFile: (*os.File).Sync}).readLine()
	if err != nil {
		return out, err
	}
	return r.receipt(), nil
}

// createLine burns the generation and commits full coverage before activation.
// There is no opening path for an existing or uncertain period.
func createLine(ctx context.Context, plan LinePlan, line uint64, generation uint32, reading counters.Reading, now time.Time) (journal periodJournal, lease *hostingLease, record lineRecord, err error) {
	work, err := plan.bounds()
	if err != nil {
		return
	}
	record = lineRecord{Binding: lineBinding{managedSchema, line, generation, plan.Policy, reading, work, plan.Terminal}, Reading: reading, Used: plan.Policy.InitialUsedBytes, Reserved: 2 * (work + plan.Terminal), Observed: now}
	if err = record.check(); err != nil {
		return
	}
	if err = ctx.Err(); err != nil {
		return
	}
	if err = os.Mkdir(plan.Root, 0700); err != nil {
		return
	}
	defer func() {
		if err != nil {
			err = errors.Join(ErrUncertain, err)
			if lease != nil {
				err = errors.Join(err, lease.close())
			}
			if journal.root != nil {
				err = errors.Join(err, journal.root.Close())
			}
		}
	}()
	journal.syncFile = (*os.File).Sync
	if journal.root, err = openHostingRoot(plan.Root); err != nil {
		return
	}
	pin, e := record.Binding.pin()
	if e != nil {
		err = e
		return
	}
	if err = journal.createFile(periodPolicyPinFile, pin); err != nil {
		return
	}
	if err = journal.createFile(periodLeaseFile, nil); err != nil {
		return
	}
	if lease, err = acquireHostingLease(ctx, journal.root); err != nil {
		return
	}
	if err = journal.writeRecord(record); err != nil {
		return
	}
	parent, e := os.Open(filepath.Dir(plan.Root))
	if e != nil {
		err = e
		return
	}
	err = errors.Join(parent.Sync(), parent.Close())
	if err == nil && !journal.currentDirectory() {
		err = ErrUnavailable
	}
	return
}
