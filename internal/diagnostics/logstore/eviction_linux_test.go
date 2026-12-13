package logstore

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestAppendEvictsActiveSegmentForBytes(t *testing.T) {
	at := time.Unix(1700000000, 0).UTC()
	store, err := Open(filepath.Join(t.TempDir(), "logs"), Policy{SegmentBytes: 8, MaxBytes: 8, MaxFiles: 3, SegmentAge: time.Minute, MaxAge: time.Hour}, at)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, row := range [][2]string{{"events", "aa"}, {"samples", "12345"}, {"events", "bb"}, {"samples", "6"}} {
		if _, err := store.Append(row[0], []byte(row[1]), at); err != nil {
			t.Fatal(err)
		}
	}
	stats := store.Stats()
	if stats.Files != 3 || stats.ExpiredBytes != 2 || stats.RetainedBytes != 8 || stats.LostBytes != 0 {
		t.Fatalf("active eviction: %+v", stats)
	}
	for i, want := range []string{"123456", "bb"} {
		segment := store.segments[i]
		got, err := store.root.ReadFile(segment.name)
		if err != nil || string(got) != want || segment != store.active[segment.stream] {
			t.Fatalf("segment %d: %q, %v", i, got, err)
		}
	}
}

func TestAppendPartialEviction(t *testing.T) {
	for _, mode := range []string{"age", "bytes"} {
		t.Run(mode, func(t *testing.T) {
			at := time.Unix(1700000000, 0).UTC()
			dir := filepath.Join(t.TempDir(), "logs")
			policy := Policy{SegmentBytes: 8, MaxBytes: 10, MaxFiles: 5, SegmentAge: time.Minute, MaxAge: time.Hour}
			store, err := Open(dir, policy, at)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			// A younger segment between expired ones must survive compaction.
			for i, stream := range []string{"events", "samples", "stdout", "stderr"} {
				born := at
				if i == 1 {
					born = at.Add(time.Minute)
				}
				if _, err := store.Append(stream, []byte("abcd"[:i+1]), born); err != nil {
					t.Fatal(err)
				}
			}
			survivors := slices.Clone(store.segments[1:])
			when := at.Add(policy.MaxAge)
			failed := survivors[1]
			if mode == "bytes" {
				when = at
				failed = survivors[0]
			}
			name := filepath.Join(dir, failed.name)
			original := filepath.Join(t.TempDir(), "original")
			if err := os.Rename(name, original); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, []byte("other"), 0600); err != nil {
				t.Fatal(err)
			}
			n, first := store.Append("events", []byte("xx"), when)
			if n != 0 || first == nil || first.Error() != "log segment ownership changed" {
				t.Fatal("replacement admitted", n, first)
			}
			if !slices.Equal(store.segments, survivors) || len(store.active) != len(survivors) {
				t.Fatal("lost survivors or kept removed segment")
			}
			for _, segment := range survivors {
				if store.active[segment.stream] != segment || segment.file == nil {
					t.Fatal("inactive survivor", segment.stream)
				}
				if _, err := segment.file.Stat(); err != nil {
					t.Fatal(err)
				}
			}
			if n, err := store.Append("stderr", []byte("zzz"), when); n != 0 || err != first {
				t.Fatal("lost initial failure", n, err)
			}
			if err := store.Close(); !errors.Is(err, first) {
				t.Fatal("close lost initial failure", err)
			}
			if stats := store.Stats(); !stats.Failed || stats.Files != 4 || stats.ReceivedBytes != 15 || stats.WrittenBytes != 10 || stats.LostBytes != 5 || stats.ExpiredBytes != 1 || stats.RetainedBytes != 9 {
				t.Fatalf("closed: %+v", stats)
			}
			if body, err := os.ReadFile(name); err != nil || string(body) != "other" {
				t.Fatal("replacement modified", err)
			}
			if err := os.Rename(original, name); err != nil {
				t.Fatal(err)
			}
			next, err := store.Continue(at.Add(policy.MaxAge))
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			if stats := next.Stats(); stats.Failed || stats.Files != 2 || stats.ReceivedBytes != 15 || stats.WrittenBytes != 10 || stats.LostBytes != 5 || stats.ExpiredBytes != 8 || stats.RetainedBytes != 2 || next.segments[0].stream != "samples" {
				t.Fatalf("continued: %+v", stats)
			}
		})
	}
}
