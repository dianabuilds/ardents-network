package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Host operations can use other registered physical capabilities or pure path
// grammar. They cannot consult application policy when called from a domain.
func TestHostCapabilitiesHaveNoProductAuthority(t *testing.T) {
	root := repositoryRoot(t)
	walk(t, filepath.Join(root, "internal", "host"), func(path string, e os.DirEntry) {
		if e.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			pkg, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			local, ok := strings.CutPrefix(pkg, modulePath+"/")
			if ok && !hostAuthorityBoundaryPermits(relativePath(t, root, path), pkg) {
				t.Errorf("%s imports %s: its caller must own the product decision", relativePath(t, root, path), local)
			}
		}
	})
}

// Host authority is independent of package registration, including a mistaken
// new permission. Test fixtures keep their separately registered dependencies.
func hostAuthorityBoundaryPermits(source, dependency string) bool {
	if !strings.HasPrefix(source, "internal/host/") || strings.HasSuffix(source, "_test.go") {
		return true
	}
	local, ok := strings.CutPrefix(dependency, modulePath+"/")
	// Console retained its pre-move host-producer exclusion. The exact source
	// registry still admits only the original command and Application callers.
	if ok && local == "internal/host/console" {
		return false
	}
	return !ok || strings.HasPrefix(local, "internal/host/") || local == "internal/encoding/hex32"
}

// Keep the directly host-dependent product sites discoverable across build tags.
// A source move or retirement removes its old entry in the same change.
func TestDirectNativeCallsHaveRegisteredOwners(t *testing.T) {
	root := repositoryRoot(t)
	owners := make(map[string]bool)
	for line := range strings.SplitSeq(string(readProjectFile(t, root, "docs/development/native-boundaries.md")), "\n") {
		if !strings.HasPrefix(line, "| `internal/") {
			continue
		}
		cells := strings.Split(line, " | ")
		for _, name := range strings.Split(strings.Trim(cells[1], "`"), "`, `") {
			dir := strings.TrimPrefix(strings.TrimSuffix(cells[0], "`"), "| `")
			owners[dir+"/"+name] = true
		}
	}
	walk(t, filepath.Join(root, "internal"), func(path string, e os.DirEntry) {
		rel := relativePath(t, root, path)
		if e.IsDir() || !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") || strings.HasPrefix(rel, "internal/host/") {
			return
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		ast.Inspect(f, func(node ast.Node) bool {
			lit, ok := node.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			switch s {
			case "syscall", "os/exec", "os/user", "golang.org/x/sys/unix", "golang.org/x/sys/windows", "github.com/godbus/dbus/v5", "/usr/bin/busctl", "/usr/bin/systemctl", "systemctl":
				found = true
			}
			if strings.HasPrefix(s, "/proc/") || strings.HasPrefix(s, "/sys/fs/cgroup") {
				found = true
			}
			return !found
		})
		if found {
			if !owners[rel] {
				t.Errorf("%s has a direct native call: extract to its host capability or document the owner's product requirement", rel)
			}
			delete(owners, rel)
		}
	})
	for stale := range owners {
		t.Errorf("obsolete native call entry: %s", stale)
	}
}

// Moving console under host must not turn presentation into a capability
// available to other host producers, even if their registry is later widened.
func TestConsoleMoveKeepsIndependentHostProducerDenial(t *testing.T) {
	for _, source := range []string{
		"internal/host/artifacts/bounded_file.go",
		"internal/host/commandoutput/writer.go",
		"internal/host/unregistered/producer.go",
	} {
		if hostAuthorityBoundaryPermits(source, modulePath+"/internal/host/console") {
			t.Errorf("console relocation admitted host producer %s", source)
		}
	}
}
