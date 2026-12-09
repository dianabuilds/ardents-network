package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strings"
	"testing"
)

const commandGOOS = `aix|android|darwin|dragonfly|freebsd|illumos|ios|js|linux|netbsd|openbsd|plan9|solaris|wasip1|windows`

const commandGOARCH = `386|amd64|arm|arm64|loong64|mips|mips64|mips64le|mipsle|ppc64|ppc64le|riscv64|s390x|wasm`

var commandPlatformConstraint = regexp.MustCompile(`(?m)^[ \t]*//(?:go:build[ \t]+|[ \t]+\+build[ \t]+).*\b(?:` + commandGOOS + `|` + commandGOARCH + `|unix)\b`)

var commandPlatformFilename = regexp.MustCompile(`_(?:(?:` + commandGOOS + `)(?:_(?:` + commandGOARCH + `))?|(?:` + commandGOARCH + `))\.go$`)

func commandPlatformSpecific(filename string, data []byte) bool {
	return commandPlatformFilename.MatchString(filename) || commandPlatformConstraint.Match(data)
}

func commandReadsRuntimePlatform(file *ast.File) bool {
	for _, imported := range file.Imports {
		if strings.Trim(imported.Path.Value, "\"`") != "runtime" {
			continue
		}
		name := "runtime"
		if imported.Name != nil {
			name = imported.Name.Name
		}
		if name == "." {
			return true
		}
		found := false
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			base, ok := selector.X.(*ast.Ident)
			if ok && base.Name == name && (selector.Sel.Name == "GOOS" || selector.Sel.Name == "GOARCH") {
				found = true
			}
			return true
		})
		if found {
			return true
		}
	}
	return false
}

func TestCommandPlatformBoundaryRecognizesPlatformSelection(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         bool
	}{
		{"admission_linux.go", "package main\n", true},
		{"admission_windows_amd64.go", "package main\n", true},
		{"admission_freebsd.go", "package main\n", true},
		{"admission_arm64.go", "package main\n", true},
		{"admission_other.go", "//go:build !linux && !windows\n\npackage main\n", true},
		{"admission_other.go", "// +build !freebsd\n\npackage main\n", true},
		{"admission_other.go", "//go:build amd64.v2\n\npackage main\n", true},
		{"admission.go", "//go:build integration\n\npackage main\n", false},
		{"admission.go", "// platform-specific behavior belongs to its owner\npackage main\n", false},
	} {
		if got := commandPlatformSpecific(tc.name, []byte(tc.source)); got != tc.want {
			t.Errorf("%s: platform-specific = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCommandPlatformBoundaryRecognizesRuntimeSelection(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   bool
	}{
		{`package main; import "runtime"; var _ = runtime.GOOS`, true},
		{`package main; import r "runtime"; var _ = r.GOARCH`, true},
		{`package main; import . "runtime"; var _ = GOOS`, true},
		{`package main; import "runtime"; var _ = runtime.NumCPU`, false},
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "command.go", tc.source, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := commandReadsRuntimePlatform(file); got != tc.want {
			t.Errorf("%s: reads runtime platform = %v, want %v", tc.source, got, tc.want)
		}
	}
}
