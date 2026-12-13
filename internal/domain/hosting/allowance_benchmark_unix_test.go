//go:build linux || darwin

package hosting

import (
	"fmt"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
)

// Use the durable journal with fixed readings and time. Each reservation is
// returned outside the measurement so every iteration starts at the same debit.
func BenchmarkHostingAllowance(b *testing.B) {
	for _, count := range []int{1, 16} {
		for _, operation := range []string{"Sample", "Reserve", "ReserveAdditionalJoint"} {
			b.Run(fmt.Sprintf("%s/%d", operation, count), func(b *testing.B) {
				benchmarkAllowance(b, operation, count)
			})
		}
	}
}

func benchmarkAllowance(b *testing.B, operation string, count int) {
	now := time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC)
	policy := Policy{Provider: "fixture", Start: now.Add(-time.Hour), End: now.Add(time.Hour),
		Unit: "B", Quantity: 1000, Directions: "tx+rx", LowWatermarkBytes: 100}
	reading := counters.Reading{Boot: "boot"}
	for i := range count {
		name := fmt.Sprintf("eth%d", i)
		policy.Interfaces = append(policy.Interfaces, name)
		reading.Interfaces = append(reading.Interfaces, counters.Interface{Name: name, Index: uint64(i + 1)})
	}
	root := filepath.Join(b.TempDir(), "hosting")
	if err := initializeHosting(root, policy, reading, now); err != nil {
		b.Fatal(err)
	}
	owner, err := openHosting(root, func([]string) (counters.Reading, error) { return reading, nil }, func() time.Time { return now })
	if err != nil {
		b.Fatal(err)
	}
	defer owner.Close()
	ctx := b.Context()
	request := ReservationRequest{Work: Traffic{Tx: 20}, Termination: Traffic{Rx: 10}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)}
	addition := AdditionalReservationRequest{Work: JointTraffic{Tx: 10, Rx: 10, Total: 10}}
	var original *Reservation
	if operation == "ReserveAdditionalJoint" {
		original, err = owner.Reserve(ctx, request)
		if err != nil {
			b.Fatal(err)
		}
	}
	cpu := func() int64 {
		var usage syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
			b.Fatal(err)
		}
		return usage.Utime.Nano() + usage.Stime.Nano()
	}
	var elapsed int64
	b.ReportAllocs()
	for b.Loop() {
		var held *Reservation
		start := cpu()
		switch operation {
		case "Sample":
			_, err = owner.Sample(ctx, time.Second)
		case "Reserve":
			held, err = owner.Reserve(ctx, request)
		case "ReserveAdditionalJoint":
			held, err = owner.ReserveAdditionalJoint(ctx, original, addition)
		}
		elapsed += cpu() - start
		if err != nil {
			b.Fatal(err)
		}
		if held != nil {
			b.StopTimer()
			if err := held.Release(ctx); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
	}
	if original != nil {
		if err := original.Release(ctx); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(elapsed)/float64(b.N), "cpu-ns/op")
}
