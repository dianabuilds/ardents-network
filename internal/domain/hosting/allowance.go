package hosting

import (
	"errors"
	"math"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
)

// Policy is an operator-supplied billing budget. Quantity and Unit retain
// the provider's original denomination; InitialUsedBytes is its consumed floor
// at initialization, not a new allowance for each Ardents process.
type Policy struct {
	Provider          string    `json:"provider"`
	Start             time.Time `json:"start"`
	End               time.Time `json:"end"`
	Unit              string    `json:"unit"`
	Quantity          uint64    `json:"quantity"`
	Directions        string    `json:"directions"`
	Interfaces        []string  `json:"interfaces"`
	InitialUsedBytes  uint64    `json:"initial_used_bytes"`
	LowWatermarkBytes uint64    `json:"low_watermark_bytes"`
}

// Validate checks the immutable allowance declaration without observing counters
// or creating a period. It grants no reservation or initialization provenance.
func (policy Policy) Validate() error {
	_, err := policy.limit()
	return err
}

// Traffic keeps ingress and egress separate until the actual provider's
// counted directions are applied. It describes an upper reservation, not a
// measurement of useful Application bytes or an admission token's authority.
type Traffic struct {
	Tx uint64 `json:"tx"`
	Rx uint64 `json:"rx"`
}

// Observation reports a shared host's durable period accounting.
// Hosting reports pressure; the consumer owns shutdown and joined cleanup.
type Observation struct {
	UsedBytes      uint64
	ReservedBytes  uint64
	RemainingBytes uint64
	Protect        bool
	Drain          bool
}

func (policy Policy) limit() (uint64, error) {
	unit, found := hostingUnitBytes(policy.Unit)
	if !found || policy.Quantity == 0 || policy.Quantity > math.MaxUint64/unit {
		return 0, errors.New("hosting allowance denomination is invalid")
	}
	limit := policy.Quantity * unit
	if len(policy.Provider) == 0 || len(policy.Provider) > 128 || policy.Start.IsZero() || !policy.Start.Before(policy.End) ||
		policy.Start.Nanosecond() != 0 || policy.End.Nanosecond() != 0 || policy.InitialUsedBytes > limit ||
		policy.LowWatermarkBytes == 0 || policy.LowWatermarkBytes >= limit || len(policy.Interfaces) == 0 || len(policy.Interfaces) > 16 {
		return 0, errors.New("hosting allowance period or bound is invalid")
	}
	if policy.Directions != "tx" && policy.Directions != "rx" && policy.Directions != "tx+rx" {
		return 0, errors.New("hosting counted directions are invalid")
	}
	seen := make(map[string]bool, len(policy.Interfaces))
	for _, name := range policy.Interfaces {
		if name == "" || len(name) > 15 || seen[name] || name == "." || name == ".." {
			return 0, errors.New("hosting interface inventory is invalid")
		}
		for _, char := range name {
			if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '_' || char == '.') {
				return 0, errors.New("hosting interface name is invalid")
			}
		}
		seen[name] = true
	}
	return limit, nil
}

// hostingUnitBytes resolves a denomination without a per-call map allocation
// (audit DD-8).
func hostingUnitBytes(unit string) (uint64, bool) {
	switch unit {
	case "B":
		return 1, true
	case "MB":
		return 1000000, true
	case "MiB":
		return 1 << 20, true
	case "GB":
		return 1000000000, true
	case "GiB":
		return 1 << 30, true
	case "TB":
		return 1000000000000, true
	case "TiB":
		return 1 << 40, true
	}
	return 0, false
}

func (policy Policy) cost(traffic Traffic) (uint64, error) {
	switch policy.Directions {
	case "tx":
		return traffic.Tx, nil
	case "rx":
		return traffic.Rx, nil
	case "tx+rx":
		if traffic.Tx <= math.MaxUint64-traffic.Rx {
			return traffic.Tx + traffic.Rx, nil
		}
	}
	return 0, errors.New("hosting traffic accounting is unavailable")
}

// The committed snapshot keeps pending reservations after process death. A new
// process has no reservation handle with which to refund an ambiguous old job.
type hostingState struct {
	Schema   string           `json:"schema"`
	Policy   Policy           `json:"policy"`
	Used     uint64           `json:"used"`
	Reserved uint64           `json:"reserved"`
	Observed time.Time        `json:"observed"`
	Reading  counters.Reading `json:"reading"`
}

func (state *hostingState) observe(reading counters.Reading, now time.Time) error {
	if now.Before(state.Observed) || reading.Boot == "" || reading.Boot != state.Reading.Boot || len(reading.Interfaces) != len(state.Reading.Interfaces) {
		return errors.New("hosting observation continuity is unavailable")
	}
	var total Traffic
	for index, prior := range state.Reading.Interfaces {
		current := reading.Interfaces[index]
		if current.Name != prior.Name || current.Index != prior.Index || current.Tx < prior.Tx || current.Rx < prior.Rx ||
			current.Tx-prior.Tx > math.MaxUint64-total.Tx || current.Rx-prior.Rx > math.MaxUint64-total.Rx {
			return errors.New("hosting interface counters lost continuity")
		}
		total.Tx += current.Tx - prior.Tx
		total.Rx += current.Rx - prior.Rx
	}
	cost, err := state.Policy.cost(total)
	if err != nil || cost > math.MaxUint64-state.Used {
		return errors.New("hosting period counter overflow")
	}
	state.Used += cost
	state.Reading, state.Observed = reading, now
	return nil
}

// checkedPeriod pairs one journal read with its validated policy limit.
// Only hostingState is persisted. Time, usage and reservations can change
// within the transaction, so each observation still computes pressure anew.
type checkedPeriod struct {
	hostingState
	limit uint64
}

func (state checkedPeriod) observation(now time.Time) Observation {
	limit := state.limit
	result := Observation{UsedBytes: state.Used, ReservedBytes: state.Reserved, Protect: true, Drain: true}
	if now.Before(state.Policy.Start) || !now.Before(state.Policy.End) || state.Used > limit || state.Reserved > limit-state.Used {
		return result
	}
	result.RemainingBytes = limit - state.Used - state.Reserved
	result.Protect = result.RemainingBytes <= state.Policy.LowWatermarkBytes
	// Reserved work remains owned. A low watermark prevents new reservations;
	// actual consumption reaching the unreserved margin requires bounded drain.
	result.Drain = result.RemainingBytes == 0
	return result
}
