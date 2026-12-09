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

// assertDocumentedFileImports compares the documented files with the
// intersection of the package registry and the existing isolation rules.
// Inspect each package's Go files, including tests and other platforms.
func assertDocumentedFileImports(t *testing.T, root string, packages map[string][]string, registry map[string]packageRegistration) {
	t.Helper()
	for edge, documented := range readDocumentedFileImports(t, root) {
		if !registry[edge.owner].allowedImports[edge.dependency] {
			t.Errorf("file-specific import %s -> %s has no package-level registration", edge.owner, edge.dependency)
			continue
		}

		dependency := modulePath + "/" + edge.dependency
		for _, filename := range packages[filepath.Join(root, filepath.FromSlash(edge.owner))] {
			name := filepath.Base(filename)
			source := path.Join(edge.owner, name)
			allowed := sourceImportAllowed(source, dependency) && routeMigrationBoundaryPermits(source, dependency)
			if allowed != documented[name] {
				t.Errorf("file-specific import %s -> %s: package map allows=%t, isolation allows=%t", source, edge.dependency, documented[name], allowed)
			}
			delete(documented, name)
		}
		for name := range documented {
			t.Errorf("file-specific import %s -> %s names a missing Go file", path.Join(edge.owner, name), edge.dependency)
		}
	}
}
