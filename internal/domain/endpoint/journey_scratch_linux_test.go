package endpoint_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The controller registers removal before starting either participant. Its
// later cleanup closes the peers and joins the local child before removal.
func readerScratch(t *testing.T, run string) string {
	t.Helper()
	root, err := os.MkdirTemp("", "journey-reader-"+run+"-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("journey reader scratch cleanup: %v", err)
		}
	})
	return root
}

func setReaderScratch(cmd *exec.Cmd, root string) {
	cmd.Env = append(cmd.Environ(), "TMPDIR="+root)
}

// Only the controller chooses this path, under /root on the Publisher.
// An exclusive mkdir must succeed before registering removal.
type publisherDirectory string

func (dir publisherDirectory) assignment() string {
	return "run_dir='" + strings.ReplaceAll(string(dir), "'", "'\\''") + "'\n"
}

func (dir publisherDirectory) prepare() string {
	return dir.assignment() + "mkdir -m 700 -- \"$run_dir\"\n"
}

// An SSH exit does not prove that the Publisher exited. Keep the directory
// locked across exec on the host itself. Recheck identity after acquisition
// in case cleanup won the race with a delayed launch.
func (dir publisherDirectory) guard(waitSeconds int) string {
	return dir.assignment() + fmt.Sprintf(`exec 9<"$run_dir" || exit 1
flock -w %d 9 || { echo 'publisher directory busy' >&2; exit 1; }
[[ ! -L "$run_dir" && "$run_dir" -ef /proc/self/fd/9 ]] || exit 1
`, waitSeconds)
}

func (dir publisherDirectory) launch() string {
	return dir.guard(0) + `mkdir -m 700 -- "$run_dir/tmp" || exit 1
export TMPDIR="$run_dir/tmp"
`
}

func (dir publisherDirectory) remove(waitSeconds int) string {
	return dir.guard(waitSeconds) + `rm -rf -- "$run_dir"
`
}

// Use an actual exec boundary and a pipe held open halfway through a file.
// No SSH target, system service or installed artifact participates.
func TestJourneyScratch(t *testing.T) {
	parent := t.TempDir()
	t.Setenv("TMPDIR", parent)
	sibling := filepath.Join(parent, "xh-neighbor")
	if err := os.Mkdir(sibling, 0700); err != nil {
		t.Fatal(err)
	}
	neighbor := filepath.Join(sibling, "evidence")
	if err := os.WriteFile(neighbor, []byte("evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"partial", "early", "success", "interrupt"} {
		var roots [2]string
		t.Run(mode, func(t *testing.T) {
			roots[1] = readerScratch(t, mode)
			roots[0] = filepath.Join(parent, "xh-' "+mode)
			dir := publisherDirectory(roots[0])
			if mode == "partial" {
				if err := exec.Command("bash", "-c", publisherDirectory(sibling).prepare()).Run(); err == nil {
					t.Fatal("adopted existing run")
				}
				return
			}
			if err := exec.Command("bash", "-c", dir.prepare()).Run(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if out, err := exec.Command("bash", "-c", dir.remove(0)).CombinedOutput(); err != nil {
					t.Errorf("publisher cleanup: %v %s", err, out)
				}
			})
			for i, root := range roots {
				temp := root
				const transfer = `set -eu
dir=$(mktemp -d)
printf bundle > "$dir/ardents-linux-amd64"
input=$(mktemp "$dir/binary-input-XXXXXX")
printf first > "$input"
echo "$input"
read -r tail
printf %s "$tail" >> "$input"
`
				cmd := exec.CommandContext(t.Context(), "bash", "-c", transfer)
				if i == 0 {
					temp = filepath.Join(root, "tmp")
					cmd = exec.CommandContext(t.Context(), "bash", "-c", dir.launch()+`exec bash -c "$1"`, "publisher", transfer)
				} else {
					setReaderScratch(cmd, root)
				}
				cmd.Stderr = os.Stderr
				in, err := cmd.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				out, err := cmd.StdoutPipe()
				if err != nil {
					t.Fatal(err)
				}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if cmd.ProcessState == nil {
						_ = cmd.Process.Kill()
						_ = cmd.Wait()
					}
				})
				line, err := bufio.NewReader(out).ReadString('\n')
				if err != nil {
					t.Fatal(err)
				}
				path := strings.TrimSpace(line)
				if !strings.HasPrefix(path, temp+"/") {
					t.Fatal("input escaped run", path)
				}
				if i == 0 {
					if out, err := exec.Command("bash", "-c", dir.remove(0)).CombinedOutput(); err == nil || !strings.Contains(string(out), "publisher directory busy") {
						t.Fatalf("live publisher cleanup: %v %s", err, out)
					}
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "first" {
					t.Fatalf("partial file: %q %v", data, err)
				}
				switch mode {
				case "early":
					err = in.Close()
				case "success":
					_, err = io.WriteString(in, "second\n")
				case "interrupt":
					err = cmd.Process.Kill()
				}
				if err != nil {
					t.Fatal(err)
				}
				err = cmd.Wait()
				if (mode == "success") != (err == nil) {
					t.Fatalf("%s wait: %v", mode, err)
				}
				if mode == "success" {
					if data, err := os.ReadFile(path); err != nil || string(data) != "firstsecond" {
						t.Fatalf("complete file: %q %v", data, err)
					}
				}
			}
		})
		for _, root := range roots {
			if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s retained %s: %v", mode, root, err)
			}
		}
		if data, err := os.ReadFile(neighbor); err != nil || string(data) != "evidence" {
			t.Fatalf("neighbor: %q %v", data, err)
		}
	}
}
