package architecture

import (
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func assertRegisteredDependencies(t *testing.T, registry map[string]packageRegistration) {
	t.Helper()
	for owner, registration := range registry {
		for dependency := range registration.allowedImports {
			if _, exists := registry[dependency]; !exists {
				t.Errorf("package %s permits unregistered dependency %s", owner, dependency)
			}
			if isProductPackage(owner) && isLaboratoryPackage(dependency) {
				t.Errorf("product package %s cannot depend on laboratory package %s", owner, dependency)
			}
			if isProductCommand(owner) && isLaboratoryPackage(dependency) {
				t.Errorf("product command %s cannot depend on laboratory package %s", owner, dependency)
			}
		}
	}

	state := make(map[string]uint8)
	var visit func(string, []string)
	visit = func(current string, path []string) {
		if state[current] == 2 {
			return
		}
		if state[current] == 1 {
			t.Errorf("package map permits a dependency cycle: %s", strings.Join(append(path, current), " -> "))
			return
		}
		state[current] = 1
		for dependency := range registry[current].allowedImports {
			visit(dependency, append(path, current))
		}
		state[current] = 2
	}
	for directory := range registry {
		visit(directory, nil)
	}
}

func assertPackageImports(t *testing.T, directory string, files []string, registration packageRegistration, registry map[string]packageRegistration) {
	t.Helper()
	actual := make(map[string]bool)
	set := token.NewFileSet()
	for _, path := range files {
		file, err := parser.ParseFile(set, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("parse imports for %s: %v", relativePath(t, repositoryRoot(t), path), err)
			continue
		}
		for _, imported := range file.Imports {
			importPath := strings.Trim(imported.Path.Value, "\"")
			if !strings.HasPrefix(importPath, modulePath+"/") {
				continue
			}
			dependency := strings.TrimPrefix(importPath, modulePath+"/")
			if dependency == directory {
				continue
			}
			actual[dependency] = true
			if strings.HasPrefix(dependency, "experiments/") || strings.HasPrefix(dependency, "scripts/") {
				t.Errorf("maintained package %s cannot import %s", directory, dependency)
				continue
			}
			if _, exists := registry[dependency]; !exists {
				t.Errorf("package %s imports unregistered project package %s", directory, dependency)
				continue
			}
			if !registration.allowedImports[dependency] {
				t.Errorf("package %s imports %s without permission in package-map.md", directory, dependency)
			}
			if isProductPackage(directory) && isLaboratoryPackage(dependency) {
				t.Errorf("product package %s imports laboratory package %s", directory, dependency)
			}
			if isProductCommand(directory) && isLaboratoryPackage(dependency) {
				t.Errorf("product command %s imports laboratory package %s", directory, dependency)
			}
		}
	}
	for dependency := range registration.allowedImports {
		if !actual[dependency] {
			t.Errorf("package map permits unused project import %s -> %s; keep the registry factual", directory, dependency)
		}
	}
}

// Every file grant must name an existing source and satisfy the independent
// boundaries. Undocumented files receive no grant; comparing that lookup back
// to itself would not provide a separate policy oracle.
func assertDocumentedFileImports(t *testing.T, root string, packages map[string][]string, registry map[string]packageRegistration) {
	t.Helper()
	policy := readImportRegistry(t, root)
	for edge, documented := range policy.files {
		if !registry[edge.owner].allowedImports[edge.dependency] && !policy.testOnly[edge.owner][edge.dependency] {
			t.Errorf("file-specific import %s -> %s has no package-level registration", edge.owner, edge.dependency)
			continue
		}
		existing := map[string]bool{}
		for _, filename := range packages[filepath.Join(root, filepath.FromSlash(edge.owner))] {
			existing[filepath.Base(filename)] = true
		}
		for name := range documented {
			source := path.Join(edge.owner, name)
			if !existing[name] {
				t.Errorf("file-specific import %s -> %s names a missing Go file", source, edge.dependency)
				continue
			}
			dependency := modulePath + "/" + edge.dependency
			if !sourceImportBoundaryPermits(source, dependency) || !routeMigrationBoundaryPermits(source, dependency) || !hostAuthorityBoundaryPermits(source, dependency) {
				t.Errorf("file-specific import %s -> %s violates an independent boundary", source, edge.dependency)
			}
		}
	}
	for owner, dependencies := range policy.testOnly {
		if owner != unregisteredTestDirectories {
			files := packages[filepath.Join(root, filepath.FromSlash(owner))]
			if len(files) == 0 {
				t.Errorf("test-only owner has no files: %s", owner)
			}
			if _, registered := registry[owner]; registered {
				t.Errorf("test-only owner duplicates a maintained package: %s", owner)
			}
			for _, filename := range files {
				if !strings.HasSuffix(filename, "_test.go") {
					t.Errorf("test-only owner contains implementation: %s", filename)
				}
			}
		}
		for dependency := range dependencies {
			registration, exists := registry[dependency]
			if !exists || registration.name == "main" {
				t.Errorf("test-only owner %s permits non-importable package %s", owner, dependency)
			}
		}
	}
	for owner, files := range policy.selfTests {
		if _, ok := registry[owner]; !ok {
			t.Errorf("external test import names unregistered owner %s", owner)
			continue
		}
		existing := map[string]bool{}
		for _, filename := range packages[filepath.Join(root, filepath.FromSlash(owner))] {
			existing[filepath.Base(filename)] = true
		}
		for name := range files {
			if name != "all tests" && !existing[name] {
				t.Errorf("external test import names missing file %s", path.Join(owner, name))
			}
		}
	}
}
