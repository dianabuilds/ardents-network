package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixturesStartWithoutWallClockHour(t *testing.T) {
	root := repositoryRoot(t)
	for _, tree := range []string{"cmd", "internal", "scripts", "tests"} {
		walk(t, filepath.Join(root, tree), func(path string, entry os.DirEntry) {
			if entry.IsDir() || !strings.HasSuffix(path, ".go") ||
				((tree == "cmd" || tree == "internal") && !strings.HasSuffix(path, "_test.go")) {
				return
			}
			positions := token.NewFileSet()
			file, err := parser.ParseFile(positions, path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, position := range wallClockHourDependencies(file) {
				at := positions.Position(position)
				t.Errorf("%s:%d: test fixture depends on the real UTC hour; use controlled fixture time", relativePath(t, root, path), at.Line)
			}
		})
	}
}

func TestProfilePrerequisitesDoNotUseWallClockHour(t *testing.T) {
	registry := readTestProfileRegistry(t, repositoryRoot(t))
	for _, profile := range registry.Profiles {
		for _, prerequisite := range append([]string{profile.InvalidEnvironment}, profile.Prerequisites...) {
			description := strings.ToLower(prerequisite)
			hour := strings.Contains(description, "utc hour") || strings.Contains(description, "permission hour") ||
				strings.Contains(description, "token hour") || strings.Contains(description, "hour boundary") ||
				strings.Contains(description, "hour-boundary") || strings.Contains(description, "next full hour")
			scheduled := strings.Contains(description, "remaining") || strings.Contains(description, "minutes left") ||
				strings.Contains(description, "time left") || strings.Contains(description, "wait") ||
				strings.Contains(description, "start at")
			if hour && scheduled {
				t.Errorf("%s has a calendar-based launch prerequisite: %q", profile.ID, prerequisite)
			}
		}
	}
}

func wallClockHourDependencies(file *ast.File) []token.Pos {
	timePackage := clockImportName(file, "time", "time")
	synthetic := syntheticTimeBodies(file)
	var violations []token.Pos
	ast.Inspect(file, func(node ast.Node) bool {
		if synthetic[node] {
			return false
		}
		switch node := node.(type) {
		case *ast.FuncDecl:
			if node.Name.Name == "WaitAdmissionHour" {
				violations = append(violations, node.Pos())
			}
		case *ast.IfStmt:
			facts := calendarFactsOf(node.Cond, timePackage)
			if facts.wall && facts.phase {
				violations = append(violations, node.Cond.Pos())
			}
		case *ast.CallExpr:
			selector, ok := node.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch selector.Sel.Name {
			case "WaitAdmissionHour":
				violations = append(violations, node.Pos())
			case "Until", "Since":
				if packageSelector(node.Fun, timePackage, selector.Sel.Name) && len(node.Args) == 1 {
					facts := calendarFactsOf(node.Args[0], timePackage)
					if facts.wall && (facts.aligned || facts.phase) {
						violations = append(violations, node.Pos())
					}
				}
			case "Sleep", "After", "NewTimer", "AfterFunc", "Sub", "Before", "Compare":
				if len(node.Args) == 0 {
					break
				}
				if packageSelector(node.Fun, timePackage, selector.Sel.Name) {
					facts := calendarFactsOf(node.Args[0], timePackage)
					if facts.wall && facts.phase {
						violations = append(violations, node.Pos())
					}
				} else if facts := calendarFactsOf(node, timePackage); facts.wall && facts.aligned && facts.addedHour {
					violations = append(violations, node.Pos())
				}
			}
		}
		return true
	})
	return violations
}

func clockImportName(file *ast.File, path, defaultName string) string {
	for _, spec := range file.Imports {
		if spec.Path.Value == `"`+path+`"` {
			if spec.Name != nil {
				return spec.Name.Name
			}
			return defaultName
		}
	}
	return ""
}

func packageSelector(expression ast.Expr, packageName, name string) bool {
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != name {
		return false
	}
	pkg, ok := selector.X.(*ast.Ident)
	return ok && pkg.Name == packageName && pkg.Obj == nil
}

// Only the callback passed to synctest owns the synthetic clock. Other
// functions in the same file may still execute on wall time.
func syntheticTimeBodies(file *ast.File) map[ast.Node]bool {
	pkg := clockImportName(file, "testing/synctest", "synctest")
	bodies := make(map[ast.Node]bool)
	named := make(map[*ast.Object]*ast.FuncDecl)
	registered := make(map[*ast.Ident]bool)
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || !packageSelector(call.Fun, pkg, "Test") || len(call.Args) != 2 {
			return true
		}
		switch callback := call.Args[1].(type) {
		case *ast.FuncLit:
			bodies[callback.Body] = true
		case *ast.Ident:
			if callback.Obj != nil {
				if decl, ok := callback.Obj.Decl.(*ast.FuncDecl); ok && decl.Body != nil {
					named[callback.Obj] = decl
					registered[callback] = true
				}
			}
		}
		return true
	})
	ast.Inspect(file, func(node ast.Node) bool {
		name, ok := node.(*ast.Ident)
		if ok {
			if decl := named[name.Obj]; decl != nil && name != decl.Name && !registered[name] {
				delete(named, name.Obj)
			}
		}
		return true
	})
	for _, decl := range named {
		bodies[decl.Body] = true
	}
	return bodies
}

type calendarFacts struct {
	wall, aligned, phase, addedHour bool
}

// Follow simple local bindings so naming a boundary or duration does not
// hide the same dependency. This check is not an interprocedural analysis.
func calendarFactsOf(expression ast.Expr, timePackage string) calendarFacts {
	var facts calendarFacts
	visited := make(map[*ast.Object]bool)
	var inspect func(ast.Node) bool
	inspect = func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.Ident:
			if node.Obj != nil && !visited[node.Obj] {
				visited[node.Obj] = true
				if value := localClockValue(node); value != nil {
					ast.Inspect(value, inspect)
				}
			}
		case *ast.CallExpr:
			selector, ok := node.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch selector.Sel.Name {
			case "Now":
				facts.wall = facts.wall || packageSelector(node.Fun, timePackage, "Now")
			case "Hour", "Minute":
				facts.phase = true
			case "Truncate", "Round", "Add":
				if len(node.Args) == 1 && clockHourDuration(node.Args[0], timePackage) {
					if selector.Sel.Name == "Add" {
						facts.addedHour = true
					} else {
						facts.aligned = true
					}
				}
			}
		}
		return true
	}
	ast.Inspect(expression, inspect)
	return facts
}

func clockHourDuration(expression ast.Expr, timePackage string) bool {
	seen := make(map[*ast.Object]bool)
	for !packageSelector(expression, timePackage, "Hour") {
		switch value := expression.(type) {
		case *ast.ParenExpr:
			expression = value.X
		case *ast.Ident:
			if value.Obj == nil || seen[value.Obj] {
				return false
			}
			seen[value.Obj] = true
			expression = localClockValue(value)
		default:
			return false
		}
	}
	return true
}

func localClockValue(name *ast.Ident) ast.Expr {
	switch decl := name.Obj.Decl.(type) {
	case *ast.AssignStmt:
		if len(decl.Lhs) == len(decl.Rhs) {
			for i, expression := range decl.Lhs {
				if identifier, ok := expression.(*ast.Ident); ok && identifier.Obj == name.Obj {
					return decl.Rhs[i]
				}
			}
		}
	case *ast.ValueSpec:
		if len(decl.Names) == len(decl.Values) {
			for i, identifier := range decl.Names {
				if identifier.Obj == name.Obj {
					return decl.Values[i]
				}
			}
		}
	}
	return nil
}

func TestWallClockHourDependencyCases(t *testing.T) {
	for _, test := range []struct {
		name, source string
		want         int
	}{
		{"direct hour wait", `func run() { time.Sleep(time.Until(time.Now().UTC().Truncate(time.Hour).Add(time.Hour))) }`, 1},
		{"local boundary and aliased import", `func run() {
			var current = clock.Now().UTC().Truncate(clock.Hour)
			next := current.Add(clock.Hour)
			if clock.Until(next) < clock.Minute { panic("too late") }
		}`, 1},
		{"deadline clamp", `func run(deadline clock.Time) {
			next := clock.Now().UTC().Truncate(clock.Hour).Add(clock.Hour)
			if next.Before(deadline) { deadline = next }
		}`, 1},
		{"local hour alias", `func run() {
			const hour = clock.Hour
			next := clock.Now().Truncate(hour).Add(hour)
			clock.Sleep(clock.Until(next))
		}`, 1},
		{"current minute gate", `func run() { if clock.Now().UTC().Minute() == 59 { panic("too late") } }`, 1},
		{"arithmetic wait", `func run() {
			minute := clock.Now().UTC().Minute()
			clock.Sleep(clock.Duration(60-minute) * clock.Minute)
		}`, 1},
		{"retired helper", `func run() { fixtures.WaitAdmissionHour(t) }`, 1},
		{"fixed elapsed duration", `func run() { clock.Sleep(clock.Until(clock.Now().Add(clock.Hour))) }`, 0},
		{"controlled clock", `func run() {
			fixtureNow := clock.Unix(1800000000, 0)
			next := fixtureNow.Truncate(clock.Hour).Add(clock.Hour)
			if next.Before(fixtureNow) { panic("bad fixture") }
		}`, 0},
		{"current hour as data", `func run() { _ = clock.Now().UTC().Truncate(clock.Hour) }`, 0},
		{"synthetic callback", `func run() { synctest.Test(t, check) }
		func check() { clock.Sleep(clock.Until(clock.Now().Truncate(clock.Hour).Add(clock.Hour))) }`, 0},
		{"shared callback", `func run() { synctest.Test(t, check); check() }
		func check() { clock.Sleep(clock.Until(clock.Now().Truncate(clock.Hour).Add(clock.Hour))) }`, 1},
		{"inline synthetic callback", `func run() { synctest.Test(t, func() {
			clock.Sleep(clock.Until(clock.Now().Truncate(clock.Hour).Add(clock.Hour)))
		}) }`, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			imports := "package fixture\nimport (clock \"time\"; \"testing/synctest\")\n"
			if test.name == "direct hour wait" {
				imports = "package fixture\nimport \"time\"\n"
			}
			file, err := parser.ParseFile(token.NewFileSet(), "fixture.go", imports+test.source, 0)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(wallClockHourDependencies(file)); got != test.want {
				t.Errorf("wall-clock hour dependencies = %d, want %d", got, test.want)
			}
		})
	}
}
