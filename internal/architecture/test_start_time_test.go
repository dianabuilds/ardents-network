package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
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
			file, err := parser.ParseFile(positions, path, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for _, position := range wallClockHourDependencies(positions, file) {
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

func TestProfileScriptsDoNotReadWallClockPhase(t *testing.T) {
	root := repositoryRoot(t)
	check := func(path string) {
		for line, text := range strings.Split(string(readProjectFile(t, root, relativePath(t, root, path))), "\n") {
			if scriptReadsWallClockPhase(text) {
				t.Errorf("%s:%d: profile script reads the real clock phase; use controlled fixture time", relativePath(t, root, path), line+1)
			}
		}
	}
	check(filepath.Join(root, "Makefile"))
	for _, tree := range []string{"scripts", "tests", ".github/workflows"} {
		walk(t, filepath.Join(root, tree), func(path string, entry os.DirEntry) {
			if entry.IsDir() {
				return
			}
			switch filepath.Ext(path) {
			case ".sh", ".bash", ".ps1", ".py", ".yml", ".yaml":
				check(path)
			}
		})
	}
}

var scriptClockPhase = regexp.MustCompile(`\bdate[ \t]+(?:(?:-u|--utc)[ \t]+)?['"]?\+%[HM](?:[:.]?%[HMSN])*(?:[ \t)'";]|$)|(?i:\(Get-Date[^)]*\)\.(?:Hour|Minute)\b)|\bdatetime\.now\([^)]*\)\.(?:hour|minute)\b`)

func scriptReadsWallClockPhase(line string) bool {
	return !strings.HasPrefix(strings.TrimSpace(line), "#") && scriptClockPhase.MatchString(line)
}

func wallClockHourDependencies(positions *token.FileSet, file *ast.File) []token.Pos {
	bindings := testClockBindings(positions, file)
	timePackage := clockImportName(file, "time", "time")
	synthetic := syntheticTimeBodies(file, bindings)
	var violations []token.Pos
	ast.Inspect(file, func(node ast.Node) bool {
		if synthetic[node] {
			return false
		}
		var condition ast.Expr
		switch node := node.(type) {
		case *ast.FuncDecl:
			if node.Name.Name == "WaitAdmissionHour" {
				violations = append(violations, node.Pos())
			}
		case *ast.IfStmt:
			condition = node.Cond
		case *ast.ForStmt:
			condition = node.Cond
		case *ast.CallExpr:
			selector, ok := node.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch selector.Sel.Name {
			case "WaitAdmissionHour":
				violations = append(violations, node.Pos())
			case "Until", "Since":
				if bindings.packageSelector(node.Fun, timePackage, selector.Sel.Name) && len(node.Args) == 1 {
					facts := bindings.calendarFactsOf(node.Args[0], timePackage)
					if facts.wall && (facts.aligned || facts.phase) {
						violations = append(violations, node.Pos())
					}
				}
			case "Sleep", "After", "NewTimer", "AfterFunc", "Sub", "Before", "Compare":
				if len(node.Args) == 0 {
					break
				}
				if bindings.packageSelector(node.Fun, timePackage, selector.Sel.Name) {
					facts := bindings.calendarFactsOf(node.Args[0], timePackage)
					if facts.wall && facts.phase {
						violations = append(violations, node.Pos())
					}
				} else if facts := bindings.calendarFactsOf(node, timePackage); facts.wall && facts.aligned && facts.addedHour {
					violations = append(violations, node.Pos())
				}
			}
		}
		if condition != nil {
			facts := bindings.calendarFactsOf(condition, timePackage)
			if facts.wall && (facts.phase || facts.aligned && facts.equal) ||
				bindings.comparesAlignedClock(condition, timePackage) {
				violations = append(violations, condition.Pos())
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

type clockBindings struct {
	uses         map[*ast.Ident]types.Object
	values       map[types.Object]ast.Expr
	declarations map[types.Object]*ast.FuncDecl
}

type clockFixtureImports struct{}

func (clockFixtureImports) Import(path string) (*types.Package, error) {
	pkg := types.NewPackage(path, filepath.Base(path))
	pkg.MarkComplete()
	return pkg, nil
}

// Resolve local declarations without loading a platform-specific build. Other
// files and imported members are outside this check's scope. The type checker
// continues through unresolved declarations and records the local bindings.
func testClockBindings(positions *token.FileSet, file *ast.File) clockBindings {
	info := types.Info{Uses: make(map[*ast.Ident]types.Object), Defs: make(map[*ast.Ident]types.Object)}
	config := types.Config{Importer: clockFixtureImports{}, Error: func(error) {}}
	_, _ = config.Check("fixture", positions, []*ast.File{file}, &info)
	bindings := clockBindings{
		uses:         info.Uses,
		values:       make(map[types.Object]ast.Expr),
		declarations: make(map[types.Object]*ast.FuncDecl),
	}
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncDecl:
			bindings.declarations[info.Defs[node.Name]] = node
		case *ast.AssignStmt:
			if len(node.Lhs) == len(node.Rhs) {
				for index, left := range node.Lhs {
					if name, ok := left.(*ast.Ident); ok && info.Defs[name] != nil {
						bindings.values[info.Defs[name]] = node.Rhs[index]
					}
				}
			}
		case *ast.ValueSpec:
			if len(node.Names) == len(node.Values) {
				for index, name := range node.Names {
					if obj := info.Defs[name]; obj != nil {
						bindings.values[obj] = node.Values[index]
					}
				}
			}
		}
		return true
	})
	return bindings
}

func (bindings clockBindings) packageSelector(expression ast.Expr, packageName, name string) bool {
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != name {
		return false
	}
	pkg, ok := selector.X.(*ast.Ident)
	if !ok || pkg.Name != packageName {
		return false
	}
	_, imported := bindings.uses[pkg].(*types.PkgName)
	return imported
}

// Only the callback passed to synctest owns the synthetic clock. Other
// functions in the same file may still execute on wall time.
func syntheticTimeBodies(file *ast.File, bindings clockBindings) map[ast.Node]bool {
	pkg := clockImportName(file, "testing/synctest", "synctest")
	bodies := make(map[ast.Node]bool)
	named := make(map[types.Object]*ast.FuncDecl)
	registered := make(map[*ast.Ident]bool)
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || !bindings.packageSelector(call.Fun, pkg, "Test") || len(call.Args) != 2 {
			return true
		}
		switch callback := call.Args[1].(type) {
		case *ast.FuncLit:
			bodies[callback.Body] = true
		case *ast.Ident:
			obj := bindings.uses[callback]
			if decl := bindings.declarations[obj]; obj != nil && decl != nil && decl.Body != nil {
				named[obj] = decl
				registered[callback] = true
			}
		}
		return true
	})
	ast.Inspect(file, func(node ast.Node) bool {
		name, ok := node.(*ast.Ident)
		if ok {
			if obj := bindings.uses[name]; named[obj] != nil && !registered[name] {
				delete(named, obj)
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
	wall, aligned, phase, addedHour, equal bool
}

func (bindings clockBindings) comparesAlignedClock(condition ast.Expr, timePackage string) bool {
	comparison, ok := condition.(*ast.BinaryExpr)
	if !ok || comparison.Op != token.EQL && comparison.Op != token.NEQ {
		return false
	}
	for _, operand := range []ast.Expr{comparison.X, comparison.Y} {
		call, ok := operand.(*ast.CallExpr)
		if !ok {
			continue
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if ok && (selector.Sel.Name == "Truncate" || selector.Sel.Name == "Round") {
			facts := bindings.calendarFactsOf(operand, timePackage)
			if facts.wall && facts.aligned {
				return true
			}
		}
	}
	return false
}

// Follow simple local bindings so naming a boundary or duration does not
// hide the same dependency. This check is not an interprocedural analysis.
func (bindings clockBindings) calendarFactsOf(expression ast.Expr, timePackage string) calendarFacts {
	var facts calendarFacts
	visited := make(map[types.Object]bool)
	var inspect func(ast.Node) bool
	inspect = func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.Ident:
			if obj := bindings.uses[node]; obj != nil && !visited[obj] {
				visited[obj] = true
				if value := bindings.values[obj]; value != nil {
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
				facts.wall = facts.wall || bindings.packageSelector(node.Fun, timePackage, "Now")
			case "Hour", "Minute":
				facts.phase = true
			case "Equal":
				name, identifier := selector.X.(*ast.Ident)
				_, imported := bindings.uses[name].(*types.PkgName)
				facts.equal = facts.equal || !identifier || !imported
			case "Truncate", "Round", "Add":
				if len(node.Args) == 1 && bindings.clockHourDuration(node.Args[0], timePackage) {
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

func (bindings clockBindings) clockHourDuration(expression ast.Expr, timePackage string) bool {
	seen := make(map[types.Object]bool)
	for !bindings.packageSelector(expression, timePackage, "Hour") {
		switch value := expression.(type) {
		case *ast.ParenExpr:
			expression = value.X
		case *ast.Ident:
			obj := bindings.uses[value]
			if obj == nil || seen[obj] {
				return false
			}
			seen[obj] = true
			expression = bindings.values[obj]
		default:
			return false
		}
	}
	return true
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
		{"current hour equality gate", `func run(start clock.Time) {
			if !clock.Now().Truncate(clock.Hour).Equal(start) { panic("too late") }
		}`, 1},
		{"current UTC minute loop", `func run() {
			for clock.Now().UTC().Minute() == 59 { clock.Sleep(clock.Second) }
		}`, 1},
		{"current UTC hour loop", `func run(start clock.Time) {
			for clock.Now().UTC().Truncate(clock.Hour) == start { clock.Sleep(clock.Second) }
		}`, 1},
		{"controlled minute loop", `func run() {
			fixtureNow := clock.Unix(1800000000, 0)
			for fixtureNow.UTC().Minute() == 59 { fixtureNow = fixtureNow.Add(clock.Minute) }
		}`, 0},
		{"wire equality after selecting the current hour", `func run(expected []byte) {
			wire := prepare(clock.Now().Truncate(clock.Hour))
			if !bytes.Equal(wire, expected) { panic("changed wire data") }
		}`, 0},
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
			imports := "package fixture\nimport (clock \"time\"; \"bytes\"; \"testing/synctest\")\n"
			if test.name == "direct hour wait" {
				imports = "package fixture\nimport \"time\"\n"
			}
			positions := token.NewFileSet()
			file, err := parser.ParseFile(positions, "fixture.go", imports+test.source, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(wallClockHourDependencies(positions, file)); got != test.want {
				t.Errorf("wall-clock hour dependencies = %d, want %d", got, test.want)
			}
		})
	}
}

func TestScriptWallClockPhaseCases(t *testing.T) {
	for _, test := range []struct {
		line string
		want bool
	}{
		{`minute=$(date -u '+%M')`, true},
		{`hour=$$(date --utc +%H)`, true},
		{`while test "$(date -u +%H:%M)" = "03:59"; do sleep 1; done`, true},
		{`clock=$(date --utc '+%H:%M:%S')`, true},
		{`date -u +%Y-%m-%dT%H:%M:%SZ`, false},
		{`if ((Get-Date).Minute -gt 45) { exit 2 }`, true},
		{`if datetime.now(timezone.utc).minute == 59:`, true},
		{`date -u -Ins`, false},
		{`month=$(date -u +%m)`, false},
		{`date -u -s "$guest_utc" -Ins`, false},
		{`print(fixture_time.minute)`, false},
		{`# minute=$(date -u '+%M')`, false},
	} {
		if got := scriptReadsWallClockPhase(test.line); got != test.want {
			t.Errorf("scriptReadsWallClockPhase(%q) = %t, want %t", test.line, got, test.want)
		}
	}
}
