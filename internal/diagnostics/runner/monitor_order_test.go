//go:build linux

package runner

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Leave both consumers paused until the producers finish. Any blocking offer
// would require a consumer to make progress.
func pausedMonitor(file, console int) *monitorDelivery {
	return &monitorDelivery{
		fileQueue:    make(chan monitorRecord, file),
		consoleQueue: make(chan []byte, console),
		console:      os.Stdout,
	}
}

func monitorLine(t *testing.T, row monitorLogRow) []byte {
	t.Helper()
	body, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	return append(body, '\n')
}

func TestMonitorConcurrentDeliveryOrder(t *testing.T) {
	const sample = `{"schema":"ardents-node-event-v1","kind":"resource-sample","state":"OBSERVED","resource":{"memory.current":1024}}`
	const pairs = 16
	d := pausedMonitor(4*pairs, 2*pairs)
	ready := make(chan struct{}, 2)
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, stream := range []string{"stdout", "stderr"} {
		go func() {
			input := strings.NewReader(strings.Repeat("notice\n"+sample+"\n", pairs))
			ready <- struct{}{}
			<-start
			done <- d.drain(input, stream)
		}()
	}
	<-ready
	<-ready
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	state := d.snapshot()
	if state.QueueDroppedBytes != 0 || state.ConsoleDroppedBytes != 0 ||
		len(d.fileQueue) != 4*pairs || len(d.consoleQueue) != 2*pairs ||
		len(state.Tail) != 2*pairs || state.LatestSample == nil ||
		state.TotalRows != 2*pairs || state.TotalSamples != 2*pairs {
		t.Fatal("incomplete delivery")
	}
	var events, samples int
	for len(d.fileQueue) > 0 {
		record := <-d.fileQueue
		var row monitorLogRow
		if err := json.Unmarshal(record.body, &row); err != nil {
			t.Fatal(err)
		}
		switch record.stream {
		case "events":
			if events >= len(state.Tail) || row.Sequence != uint64(events+1) ||
				!bytes.Equal(record.body, monitorLine(t, state.Tail[events])) {
				t.Fatalf("event %d out of order or different from tail", events+1)
			}
			console := <-d.consoleQueue
			if !bytes.Equal(console, record.body) || &console[0] != &record.body[0] {
				t.Fatalf("console and file did not share event %d", events+1)
			}
			events++
		case "samples":
			samples++
			if row.Sequence != uint64(samples) || row.Entry.Kind != "resource-sample" {
				t.Fatalf("unexpected sample %d at position %d", row.Sequence, samples)
			}
			if samples == 2*pairs && !bytes.Equal(record.body, monitorLine(t, *state.LatestSample)) {
				t.Fatal("last sample differs from snapshot")
			}
		default:
			t.Fatalf("unexpected stream %q", record.stream)
		}
	}
	if events != 2*pairs || samples != 2*pairs {
		t.Fatalf("events=%d samples=%d", events, samples)
	}
}

func TestMonitorIndependentQueueLoss(t *testing.T) {
	d := pausedMonitor(1, 1)
	d.row("stdout", []byte("first"), false)
	<-d.consoleQueue // only the file queue remains full
	d.row("stderr", []byte("second"), false)
	first := <-d.fileQueue // only the console queue remains full
	d.row("stdout", []byte("third"), false)
	state := d.snapshot()
	if len(state.Tail) != 3 || len(d.consoleQueue) != 1 || len(d.fileQueue) != 1 {
		t.Fatal("saturated sink stalled the other sink or the tail")
	}
	second, third := <-d.consoleQueue, <-d.fileQueue
	if !bytes.Equal(first.body, monitorLine(t, state.Tail[0])) ||
		!bytes.Equal(second, monitorLine(t, state.Tail[1])) ||
		!bytes.Equal(third.body, monitorLine(t, state.Tail[2])) ||
		state.QueueDroppedBytes != int64(len(second)) || state.ConsoleDroppedBytes != int64(len(third.body)) {
		t.Fatalf("unexpected gaps or losses: file=%d console=%d", state.QueueDroppedBytes, state.ConsoleDroppedBytes)
	}
}

func TestMonitorRawBufferReuseAndLoss(t *testing.T) {
	d := pausedMonitor(1, 1)
	d.state.Raw = true
	first := strings.Repeat("a", lineLimit-1) + "\n"
	second := strings.Repeat("b", lineLimit-1) + "\n"
	if err := d.drain(strings.NewReader(first+second), "stderr"); err != nil {
		t.Fatal(err)
	}
	state := d.snapshot()
	if len(d.fileQueue) != 1 || len(d.consoleQueue) != 1 || len(state.Tail) != 2 || state.StderrBytes != int64(len(first+second)) {
		t.Fatal("raw capture did not drain both buffers")
	}
	raw := <-d.fileQueue
	if raw.stream != "stderr" || string(raw.body) != first {
		t.Fatal("next read overwrote retained raw fragment")
	}
	a, b := monitorLine(t, state.Tail[0]), monitorLine(t, state.Tail[1])
	if !bytes.Equal(<-d.consoleQueue, a) || state.ConsoleDroppedBytes != int64(len(b)) ||
		state.QueueDroppedBytes != int64(len(a)+len(second)+len(b)) {
		t.Fatalf("unexpected raw loss: file=%d console=%d", state.QueueDroppedBytes, state.ConsoleDroppedBytes)
	}
}
