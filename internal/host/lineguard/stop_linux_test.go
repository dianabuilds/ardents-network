package lineguard

import (
	"os"
	"syscall"
	"testing"
	"time"
)

func TestStopPipeOnlyRevokes(t *testing.T) {
	for _, mode := range []string{"already closed", "unconsumed reply", "exit", "unexpected byte", "caller", "shared"} {
		t.Run(mode, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			defer r.Close()
			if mode == "already closed" {
				_ = w.Close()
			}
			if mode == "unconsumed reply" {
				_, _ = w.WriteString("LIVE\n")
			}
			fd, e := syscall.Dup(int(r.Fd()))
			if e != nil {
				t.Fatal(e)
			}
			ctx, stop, e := watch(t.Context(), fd)
			if mode == "already closed" || mode == "unconsumed reply" {
				if e == nil {
					stop()
					t.Fatal("accepted unavailable line")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			defer stop()
			if ctx.Err() != nil {
				t.Fatal(ctx.Err())
			}
			switch mode {
			case "caller":
				stop()
			case "unexpected byte":
				_, _ = w.WriteString("x")
			case "shared":
				fd2, err := syscall.Dup(fd)
				if err != nil {
					t.Fatal(err)
				}
				other, end, err := watch(t.Context(), fd2)
				if err != nil {
					t.Fatal(err)
				}
				defer end()
				_ = w.Close()
				select {
				case <-other.Done():
				case <-time.After(time.Second):
					t.Fatal("other watcher remained live")
				}
			default:
				_ = w.Close()
			}
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
				t.Fatal("reader did not cancel")
			}
		})
	}
}
