package architecture

import (
	"path"
	"regexp"
	"strings"
	"testing"
)

type packageRegistration struct {
	name           string
	allowedImports map[string]bool
}

func readPackageRegistry(t *testing.T, root string) map[string]packageRegistration {
	t.Helper()
	registry := make(map[string]packageRegistration)
	contents := string(readProjectFile(t, root, "docs/development/package-map.md"))
	inlineCode := regexp.MustCompile("`([^`]+)`")
	for line := range strings.SplitSeq(contents, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "| `cmd/") && !strings.HasPrefix(trimmed, "| `internal/") && !strings.HasPrefix(trimmed, "| `tests/") {
			continue
		}
		cells := strings.Split(strings.Trim(trimmed, "|"), "|")
		if len(cells) != 4 {
			t.Fatalf("package map row must have four columns: %s", trimmed)
		}
		directoryMatch := inlineCode.FindStringSubmatch(cells[0])
		declarationMatch := inlineCode.FindStringSubmatch(cells[1])
		if len(directoryMatch) != 2 || len(declarationMatch) != 2 || !strings.HasPrefix(declarationMatch[1], "package ") {
			t.Fatalf("invalid package map registration: %s", trimmed)
		}
		directory := directoryMatch[1]
		if _, duplicate := registry[directory]; duplicate {
			t.Fatalf("duplicate package map registration: %s", directory)
		}
		allowed := make(map[string]bool)
		for _, match := range inlineCode.FindAllStringSubmatch(cells[3], -1) {
			if strings.HasPrefix(match[1], "cmd/") || strings.HasPrefix(match[1], "internal/") || strings.HasPrefix(match[1], "tests/") {
				allowed[match[1]] = true
			}
		}
		registry[directory] = packageRegistration{
			name:           strings.TrimPrefix(declarationMatch[1], "package "),
			allowedImports: allowed,
		}
	}
	if len(registry) == 0 {
		t.Fatal("package map contains no maintained package registrations")
	}
	return registry
}

type fileImportEdge struct {
	owner      string
	dependency string
}

func readDocumentedFileImports(t *testing.T, root string) map[fileImportEdge]map[string]bool {
	t.Helper()
	const heading = "\n## File-specific project imports\n"
	const table = "\n| Importing package | Imported package | Allowed Go files |\n| --- | --- | --- |\n"
	contents := string(readProjectFile(t, root, "docs/development/package-map.md"))
	_, section, ok := strings.Cut(contents, heading)
	if !ok {
		t.Fatal("package map has no file-specific project imports section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	_, rows, ok := strings.Cut(section, table)
	if !ok || strings.TrimSpace(rows) == "" {
		t.Fatal("package map has no file-specific project imports table")
	}

	edges := make(map[fileImportEdge]map[string]bool)
	for line := range strings.SplitSeq(strings.TrimSpace(rows), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) != 5 || cells[0] != "" || cells[4] != "" {
			t.Fatalf("invalid file-specific import row: %s", line)
		}
		edge := fileImportEdge{
			owner:      strings.TrimSpace(cells[1]),
			dependency: strings.TrimSpace(cells[2]),
		}
		if _, exists := edges[edge]; exists {
			t.Fatalf("duplicate file-specific import %s -> %s", edge.owner, edge.dependency)
		}
		files := make(map[string]bool)
		for item := range strings.SplitSeq(cells[3], ",") {
			name := strings.Trim(strings.TrimSpace(item), "`")
			if name != path.Base(name) || !strings.HasSuffix(name, ".go") || files[name] {
				t.Fatalf("invalid or duplicate file in file-specific import row: %s", line)
			}
			files[name] = true
		}
		edges[edge] = files
	}
	return edges
}
