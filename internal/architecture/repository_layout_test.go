package architecture

import (
	"bytes"
	"errors"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const modulePath = "github.com/dianabuilds/ardents-network"

var forbiddenPackageNames = map[string]bool{
	"adapters":   true,
	"api":        true,
	"common":     true,
	"interfaces": true,
	"misc":       true,
	"models":     true,
	"pkg":        true,
	"sdk":        true,
	"services":   true,
	"src":        true,
	"types":      true,
	"util":       true,
}

var forbiddenGoFileNames = map[string]bool{
	"common.go": true, "helpers.go": true, "misc.go": true, "model.go": true,
	"support.go": true, "types.go": true, "util.go": true,
}

func TestRepositoryArchitecture(t *testing.T) {
	t.Parallel()
	root := repositoryRoot(t)

	assertRequiredProjectFiles(t, root)
	assertSingleModule(t, root)
	assertDependenciesRegistered(t, root)
	assertGoFilesAreProjectCode(t, root)
	assertPackages(t, root)
	assertQualityWiring(t, root)
	assertRepositoryContainsNoArtifacts(t, root)
}

func assertRequiredProjectFiles(t *testing.T, root string) {
	t.Helper()
	required := []string{
		"go.mod", "Makefile", "CONTRIBUTING.md", ".github/workflows/quality.yml", ".githooks/pre-commit",
		"docs/development/testing.md", "docs/development/dependencies.md",
		"docs/development/repository-layout.md", "docs/development/package-map.md",
		"docs/development/ownership.json",
		"docs/development/documentation.md",
		"docs/development/scoped-risk-exceptions.md",
		"tests/profiles/profiles.json",
	}
	for _, relative := range required {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(relative))); err != nil || info.IsDir() {
			t.Errorf("required project file %q is missing", relative)
		}
	}
}

func assertSingleModule(t *testing.T, root string) {
	t.Helper()
	var modules []string
	walk(t, root, func(path string, entry os.DirEntry) {
		if !entry.IsDir() && entry.Name() == "go.mod" {
			modules = append(modules, relativePath(t, root, path))
		}
	})
	// The walker skips the dependency source of ADR-0136, which is a nested
	// module of one patched dependency and not maintained project code.
	// TestQuicGoSourceIsPublishedModuleWithOnePatch proves its identity.
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(quicGoSource), "go.mod")); err == nil {
		modules = append(modules, quicGoSource+"/go.mod")
	} else if !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if len(modules) == 2 && modules[0] == "go.mod" && modules[1] == quicGoSource+"/go.mod" {
		return
	}
	if len(modules) != 1 || modules[0] != "go.mod" {
		t.Errorf("project must have exactly one root Go module; found %v", modules)
	}
}

func assertPackages(t *testing.T, root string) {
	t.Helper()
	packages := make(map[string][]string)
	seen := make(map[string]bool)
	registry := readPackageRegistry(t, root)
	assertRegisteredDependencies(t, registry)
	walk(t, root, func(path string, entry os.DirEntry) {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			return
		}
		directory := filepath.Dir(path)
		packages[directory] = append(packages[directory], path)
	})

	for directory, files := range packages {
		relativeDirectory := relativePath(t, root, directory)
		packageName, maintained := assertPackage(t, root, relativeDirectory, files)
		if !maintained {
			continue
		}
		registration, registered := registry[relativeDirectory]
		if !registered {
			t.Errorf("maintained package is not registered in docs/development/package-map.md: %s", relativeDirectory)
			continue
		}
		seen[relativeDirectory] = true
		if packageName != registration.name {
			t.Errorf("package %s is named %q, want %q", relativeDirectory, packageName, registration.name)
		}
		assertPackageImports(t, relativeDirectory, files, registration, registry)
	}
	for directory := range registry {
		if !seen[directory] {
			t.Errorf("package map entry has no maintained package: %s", directory)
		}
	}
	assertDocumentedFileImports(t, root, packages, registry)
}

func isProductPackage(directory string) bool {
	return strings.HasPrefix(directory, "internal/") &&
		directory != "internal/architecture" &&
		!isLaboratoryPackage(directory)
}

func isLaboratoryPackage(directory string) bool {
	return strings.HasPrefix(directory, "internal/lab/")
}

func isProductCommand(directory string) bool {
	return strings.HasPrefix(directory, "cmd/") && !strings.HasSuffix(directory, "-lab")
}

func assertPackage(t *testing.T, root, relativeDirectory string, files []string) (string, bool) {
	t.Helper()
	set := token.NewFileSet()
	hasPackageDoc := false
	exported := 0
	productionFiles := 0
	packageName := ""

	for _, path := range files {
		relative := relativePath(t, root, path)
		if strings.HasPrefix(relative, "cmd/") && strings.HasSuffix(relative, "_test.go") {
			t.Errorf("command test belongs with its owner or in the process suite: %s", relative)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("read %s: %v", relative, err)
			continue
		}
		if formatted, err := format.Source(data); err != nil {
			t.Errorf("parse/format %s: %v", relative, err)
		} else if !bytes.Equal(data, formatted) {
			t.Errorf("Go file is not gofmt-formatted: %s", relative)
		}
		if relativeDirectory == "cmd/ardents-next" && commandPlatformSpecific(relative, data) {
			t.Errorf("platform-specific implementation belongs with its owner: %s", relative)
		}
		file, err := parser.ParseFile(set, path, data, parser.ParseComments)
		if err != nil {
			t.Errorf("parse %s: %v", relative, err)
			continue
		}
		if relativeDirectory == "cmd/ardents-next" && commandReadsRuntimePlatform(file) {
			t.Errorf("runtime platform selection belongs with its owner: %s", relative)
		}
		if packageName == "" || !strings.HasSuffix(relative, "_test.go") {
			packageName = file.Name.Name
		}
		if file.Doc != nil {
			hasPackageDoc = true
		}
		if !strings.HasSuffix(relative, "_test.go") && !isBuildIgnored(data) {
			productionFiles++
			if forbiddenGoFileNames[filepath.Base(relative)] {
				t.Errorf("production filename hides its responsibility: %s", relative)
			}
			exported += inspectProductionFile(t, relative, file)
		}
	}
	if forbiddenPackageNames[packageName] {
		t.Errorf("package %q is a vague junk-drawer name: %s", packageName, relativeDirectory)
	}
	for segment := range strings.SplitSeq(relativeDirectory, "/") {
		if forbiddenPackageNames[segment] {
			t.Errorf("package path uses vague junk-drawer segment %q: %s", segment, relativeDirectory)
		}
	}
	if productionFiles > 0 && !hasPackageDoc {
		t.Errorf("package lacks a package comment: %s", relativeDirectory)
	}
	if strings.HasPrefix(relativeDirectory, "cmd/") {
		if exported > 0 {
			t.Errorf("command package exposes %d symbols; behavior belongs in an internal Module: %s", exported, relativeDirectory)
		}
	}
	return packageName, productionFiles > 0
}

func inspectProductionFile(t *testing.T, relative string, file *ast.File) int {
	t.Helper()
	exported := 0
	for _, imported := range file.Imports {
		path := strings.Trim(imported.Path.Value, "\"")
		if path == "C" || path == "unsafe" {
			t.Errorf("first-party cgo/unsafe requires a superseding ADR: %s imports %q", relative, path)
		}
		if strings.HasPrefix(path, modulePath+"/experiments") {
			t.Errorf("project code cannot import experiments: %s", relative)
		}
	}
	ast.Inspect(file, func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.FuncDecl:
			if ast.IsExported(value.Name.Name) && exportedReceiver(value.Recv) {
				exported++
			}
			if value.Name.Name == "init" {
				t.Errorf("implicit init functions are forbidden: %s", relative)
			}
		case *ast.GenDecl:
			for _, spec := range value.Specs {
				switch declaration := spec.(type) {
				case *ast.TypeSpec:
					if ast.IsExported(declaration.Name.Name) {
						exported++
					}
				case *ast.ValueSpec:
					for _, name := range declaration.Names {
						if ast.IsExported(name.Name) {
							exported++
						}
					}
				}
			}
		case *ast.CallExpr:
			if identifier, ok := value.Fun.(*ast.Ident); ok && identifier.Name == "panic" {
				t.Errorf("first-party panic is forbidden: %s", relative)
			}
		}
		return true
	})
	return exported
}

func exportedReceiver(receiver *ast.FieldList) bool {
	if receiver == nil {
		return true
	}
	value := receiver.List[0].Type
	if pointer, ok := value.(*ast.StarExpr); ok {
		value = pointer.X
	}
	identifier, ok := value.(*ast.Ident)
	return ok && ast.IsExported(identifier.Name)
}
