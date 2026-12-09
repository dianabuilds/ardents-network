package architecture

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func assertDependenciesRegistered(t *testing.T, root string) {
	t.Helper()
	moduleFile, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("open go.mod: %v", err)
	}
	defer moduleFile.Close()
	registry, err := os.ReadFile(filepath.Join(root, "docs", "development", "dependencies.md"))
	if err != nil {
		t.Fatalf("read dependency register: %v", err)
	}
	inRequireBlock := false
	scanner := bufio.NewScanner(moduleFile)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "require (" {
			inRequireBlock = true
			continue
		}
		if inRequireBlock && line == ")" {
			inRequireBlock = false
			continue
		}
		if after, ok := strings.CutPrefix(line, "require "); ok {
			line = strings.TrimSpace(after)
		} else if !inRequireBlock {
			continue
		}
		module := strings.Fields(line)
		if len(module) > 0 && !bytes.Contains(registry, []byte("`"+module[0]+"`")) {
			t.Errorf("dependency %q is missing from docs/development/dependencies.md", module[0])
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan go.mod: %v", err)
	}
}
