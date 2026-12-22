package architecture

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDevelopmentCommands(t *testing.T) {
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python"
	}
	cmd := exec.CommandContext(t.Context(), python, "-I", "-S", "-c", `
import shutil, subprocess, sys
from pathlib import Path

def write(name, text):
    path = Path(name)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")

def run(*args):
    return subprocess.check_output(args, encoding="utf-8")

def dev(*args):
    return run(sys.executable, "-I", "-S", "scripts/dev.py", *args)

run("git", "init", "-q")
Path("scripts").mkdir()
shutil.copy(sys.argv[1], "scripts/dev.py")
write("go.mod", "module example.test/project\n\ngo 1.27.5\n")
write("docs/README.md", "| Budget | [Admission](admission.md) |")
write("docs/development/domain-map.md", "| Admission | grants |")
write("docs/development/package-map.md", "| " + chr(96) + "internal/domain/admission" + chr(96) + " |")
write("tests/profiles/deterministic-packages.txt", "example.test/project/internal/domain/admission\n")
write("internal/domain/admission/doc.go", "package admission")
write("internal/user/use.go", 'package user\nimport "example.test/project/internal/domain/admission"')
write("internal/probe/use_test.go", 'package probe\nimport "example.test/project/internal/domain/admission"')
run("git", "add", ".")
run("git", "-c", "core.hooksPath=absent-hooks", "-c", "user.name=Fixture",
    "-c", "user.email=fixture@example.invalid", "commit", "-qm", "initial")
write("draft", "untracked data")
before = run("git", "status", "--porcelain")
context = dev("context", "--base", "HEAD", "--handoff")
assert run("git", "rev-parse", "HEAD").strip() in context
assert "?? draft" in context and "Next exact action" in context and "untracked data" not in context
assert "Task issue and owner" in context and "Candidate and review status" in context
assert "Live processes and leases" in context and "Model, skills" not in context
info = dev("domain", "admission").replace(chr(92), "/")
for marker in ("domain-map.md:1", "package-map.md:1", "deterministic-packages.txt", "internal/user"):
    assert marker in info, info
assert "internal/probe" not in info, info
assert before == run("git", "status", "--porcelain")
`, filepath.Join(repositoryRoot(t), "scripts", "dev.py"))
	cmd.Dir, cmd.Env = t.TempDir(), isolatedFixtureEnvironment()
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("development commands: %v\n%s", err, output)
	}
}
