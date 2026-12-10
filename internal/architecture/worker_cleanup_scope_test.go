package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

func TestWorkerCleanupEvidenceHasOnlyInstalledCallers(t *testing.T) {
	root := repositoryRoot(t)
	const runtimePrefix = "internal/domain/execution/runtime/"
	const endpointPrefix = "internal/domain/endpoint/"
	callers := map[string]string{
		runtimePrefix + "activation_observation_installed_linux_test.go":       "document_worker_installed",
		runtimePrefix + "endpoint_death_installed_linux_test.go":               "document_worker_installed",
		runtimePrefix + "hostile_tree_installed_linux_test.go":                 "document_worker_installed",
		endpointPrefix + "connection_accepted_request_installed_linux_test.go": "document_worker_installed",
		endpointPrefix + "connection_installed_linux_test.go":                  "document_worker_installed",
		runtimePrefix + "stream_qualification_installed_linux_test.go":         "stream_worker_installed",
	}
	walk(t, root, func(filename string, entry os.DirEntry) {
		if entry.IsDir() || !strings.HasSuffix(filename, ".go") {
			return
		}
		source := relativePath(t, root, filename)
		if !strings.HasPrefix(source, "internal/") && !strings.HasPrefix(source, "cmd/") && !strings.HasPrefix(source, "tests/") && !strings.HasPrefix(source, "scripts/") {
			return
		}
		file, err := parser.ParseFile(token.NewFileSet(), filename, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			var profile string
			switch selector.Sel.Name {
			case "OpenCleanupScopeEvidence", "CleanupScopeEvidenceID":
				profile = "document_worker_installed"
			case "IsStreamQualificationScope":
				profile = "stream_worker_installed"
			default:
				return true
			}
			if callers[source] != profile {
				t.Errorf("%s uses %s outside its installed profile", source, selector.Sel.Name)
			}
			return true
		})
	})

	for source, profile := range callers {
		if !strings.Contains(string(readProjectFile(t, root, source)), "&& "+profile+"\n") {
			t.Errorf("%s must select %s", source, profile)
		}
	}
}
