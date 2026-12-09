package architecture

import (
	"fmt"
	"path"
	"strings"
	"testing"
)

const unregisteredTestDirectories = "all unregistered test directories"

// importRegistry owns positive project grants. The independent boundary checks
// can refuse a grant, but cannot add an edge absent from this registry.
type importRegistry struct {
	packages  map[string]packageRegistration
	files     map[fileImportEdge]map[string]bool
	selfTests map[string]map[string]bool
	testOnly  map[string]map[string]bool
}

func readImportRegistry(t *testing.T, root string) importRegistry {
	t.Helper()
	return importRegistry{
		packages:  readPackageRegistry(t, root),
		files:     readDocumentedFileImports(t, root),
		selfTests: readSelfTestImports(t, root),
		testOnly:  readTestOnlyImports(t, root),
	}
}

func (policy importRegistry) permitsProjectImport(source, dependency string) bool {
	local, ok := strings.CutPrefix(dependency, modulePath+"/")
	if !ok {
		return false
	}
	owner := path.Dir(source)
	registration, registered := policy.packages[owner]
	if !registered {
		// The package gate separately requires registration for every directory
		// with implementation. Preserve the old scope of test-only directories.
		if !strings.HasSuffix(source, "_test.go") || (!policy.testOnly[owner][local] && !policy.testOnly[unregisteredTestDirectories][local]) {
			return false
		}
		registration.allowedImports = map[string]bool{local: true}
	}
	if local == owner {
		return strings.HasSuffix(source, "_test.go") && (policy.selfTests[owner]["all tests"] || policy.selfTests[owner][path.Base(source)])
	}
	if _, registeredDependency := policy.packages[local]; !registeredDependency {
		return false
	}
	if !registration.allowedImports[local] {
		return false
	}
	if files, scoped := policy.files[fileImportEdge{owner, local}]; scoped {
		return files[path.Base(source)]
	}
	return true
}

func (policy importRegistry) allows(source, dependency string) bool {
	// Standalone scripts retain their separate isolation policy; they are not
	// maintained Go packages and do not receive grants from the package map.
	if strings.HasPrefix(dependency, modulePath+"/") && !strings.HasPrefix(source, "scripts/") && !policy.permitsProjectImport(source, dependency) {
		return false
	}
	return sourceImportBoundaryPermits(source, dependency)
}

func readSelfTestImports(t *testing.T, root string) map[string]map[string]bool {
	t.Helper()
	result, err := parseSelfTestImports(string(readProjectFile(t, root, "docs/development/package-map.md")))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func parseSelfTestImports(content string) (map[string]map[string]bool, error) {
	_, section, ok := strings.Cut(content, "\n## External test self imports\n")
	if !ok {
		return nil, fmt.Errorf("missing external test import registry")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	_, rows, ok := strings.Cut(section, "| Package | Allowed test files |\n| --- | --- |\n")
	if !ok {
		return nil, fmt.Errorf("invalid external test import registry")
	}
	result := map[string]map[string]bool{}
	for line := range strings.SplitSeq(strings.TrimSpace(rows), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) != 4 || cells[0] != "" || cells[3] != "" {
			return nil, fmt.Errorf("invalid external test import row: %s", line)
		}
		owner := strings.TrimSpace(cells[1])
		if path.Clean(owner) != owner || strings.ContainsAny(owner, " `") || !strings.HasPrefix(owner, "internal/") && !strings.HasPrefix(owner, "cmd/") && !strings.HasPrefix(owner, "tests/") {
			return nil, fmt.Errorf("invalid external test owner: %s", owner)
		}
		if result[owner] != nil {
			return nil, fmt.Errorf("duplicate external test owner: %s", owner)
		}
		files := map[string]bool{}
		for item := range strings.SplitSeq(cells[2], ",") {
			name := strings.Trim(strings.TrimSpace(item), "`")
			if files[name] || name != "all tests" && (name != path.Base(name) || !strings.HasSuffix(name, "_test.go")) {
				return nil, fmt.Errorf("invalid external test scope: %s", line)
			}
			files[name] = true
		}
		if files["all tests"] && len(files) != 1 {
			return nil, fmt.Errorf("mixed external test scopes: %s", line)
		}
		result[owner] = files
	}
	return result, nil
}

// Test-only directories had no package-level implementation registration. Keep
// their positive scope here too, without inventing a product package or caller.
func readTestOnlyImports(t *testing.T, root string) map[string]map[string]bool {
	t.Helper()
	content := string(readProjectFile(t, root, "docs/development/package-map.md"))
	_, section, ok := strings.Cut(content, "\n## Test-only project imports\n")
	if !ok {
		t.Fatal("missing test-only import registry")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	_, rows, ok := strings.Cut(section, "| Test directory | Permitted project packages |\n| --- | --- |\n")
	if !ok {
		t.Fatal("invalid test-only import registry")
	}
	result := map[string]map[string]bool{}
	for line := range strings.SplitSeq(strings.TrimSpace(rows), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) != 4 || cells[0] != "" || cells[3] != "" {
			t.Fatalf("invalid test-only import row: %s", line)
		}
		owner := strings.TrimSpace(cells[1])
		if owner != unregisteredTestDirectories && (!strings.HasPrefix(owner, "tests/") || path.Clean(owner) != owner) || result[owner] != nil {
			t.Fatalf("invalid test-only owner: %s", owner)
		}
		deps := map[string]bool{}
		for item := range strings.SplitSeq(cells[2], ",") {
			dep := strings.Trim(strings.TrimSpace(item), "`")
			if dep == "" || deps[dep] {
				t.Fatalf("invalid test-only dependency: %s", line)
			}
			deps[dep] = true
		}
		result[owner] = deps
	}
	return result
}
