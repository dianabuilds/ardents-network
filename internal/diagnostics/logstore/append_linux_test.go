package logstore

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkAppend(b *testing.B) {
	for _, count := range []int{1, 64, 127} {
		for _, mode := range []string{"steady", "rotate", "expire"} {
			b.Run(fmt.Sprintf("%s/%d", mode, count), func(b *testing.B) {
				at := time.Unix(1700000000, 0).UTC()
				policy := Policy{SegmentBytes: 1 << 30, MaxBytes: 1 << 30, MaxFiles: count + 1, SegmentAge: time.Second, MaxAge: time.Hour}
				store, err := Open(filepath.Join(b.TempDir(), "logs"), policy, at)
				if err != nil {
					b.Fatal(err)
				}
				defer store.Close()
				body := make([]byte, 64)
				appendLine := func() {
					if n, err := store.Append("events", body, at); err != nil || n != len(body) {
						b.Fatal(n, err)
					}
				}
				// Time rotation fills the inventory without large payloads.
				fill := func() {
					for len(store.segments) < count {
						at = at.Add(policy.SegmentAge)
						appendLine()
					}
				}
				fill()
				b.ReportAllocs()
				for b.Loop() {
					switch mode {
					case "rotate":
						at = at.Add(policy.SegmentAge)
					case "expire":
						b.StopTimer()
						fill()
						at = at.Add(policy.MaxAge)
						b.StartTimer()
					}
					appendLine()
				}
			})
		}
	}
}

func BenchmarkOpenStoreStats(b *testing.B) {
	store, err := Open(filepath.Join(b.TempDir(), "logs"), Policy{SegmentBytes: 64, MaxBytes: 128, MaxFiles: 3, SegmentAge: time.Minute, MaxAge: time.Hour}, time.Now())
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	b.ReportAllocs()
	for b.Loop() {
		if !store.Stats().FilesystemAvailable {
			b.Fatal("filesystem unavailable")
		}
	}
}
