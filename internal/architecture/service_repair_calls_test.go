package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func TestRetainedProducerMutationStaysWithInstalledRepair(t *testing.T) {
	root := repositoryRoot(t)
	for _, tree := range []string{"internal", "cmd", "tests"} {
		err := filepath.WalkDir(filepath.Join(root, tree), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			for _, imported := range f.Imports {
				if imported.Path.Value != `"`+modulePath+`/internal/domain/network/state"` {
					continue
				}
				alias := "state"
				if imported.Name != nil {
					alias = imported.Name.Name
				}
				relative, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				ast.Inspect(f, func(n ast.Node) bool {
					selector, ok := n.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					pkg, ok := selector.X.(*ast.Ident)
					if !ok || pkg.Name != alias {
						return true
					}
					var allowed string
					switch selector.Sel.Name {
					case "RepairRetainedNodeDutyProducer":
						allowed = "node_repair_linux.go"
					case "RepairRetainedSourceProducer":
						allowed = "source_repair_linux.go"
					default:
						return true
					}
					if filepath.ToSlash(relative) != "internal/domain/release/infrastructure/launch/"+allowed {
						t.Errorf("%s invokes retained-producer mutation for %s", relative, selector.Sel.Name)
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
