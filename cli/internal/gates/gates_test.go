package gates

import (
	"strings"
	"testing"
)

func ids(gs []Gate) string {
	var out []string
	for _, g := range gs {
		out = append(out, g.ID)
	}
	return strings.Join(out, ",")
}

func TestDefaults(t *testing.T) {
	g := Builtin().Defaults(Go, Repo{})
	if ids(g) != "format,lint,build,types,unit,ac-tests,security-scan,contract,coverage,complexity,mutation,performance,migration,review" {
		t.Fatalf("go gates in doc 06 order: %s", ids(g))
	}
	for i, gate := range g {
		if (gate.Stage == Cheap) != (i < 6) || !gate.Available() {
			t.Errorf("%+v", gate)
		}
	}
	if !g[9].Builtin || len(g[9].Command) != 0 || !strings.Contains(strings.Join(g[8].Command, " "), "-coverprofile="+ProfilePlaceholder) {
		t.Errorf("coverage runs the tests with a profile; complexity is computed by the CLI: %+v", g[8:])
	}
	if g[0].Pass != NoOutput || g[1].Pass != NewFindings || g[4].Pass != Tests || g[1].Waivable != Human || g[2].Waivable != Never {
		t.Errorf("pass criteria and waivers: %+v", g)
	}
}

func TestNodeAndUnknownDefaults(t *testing.T) {
	node := Builtin().Defaults(Node, Repo{Scripts: map[string]bool{"lint": true, "test": true}})
	for _, gate := range node {
		has := len(gate.Command) > 0
		if want := gate.ID == "lint" || gate.ID == "unit"; has != want || gate.Available() != (want || gate.Builtin) {
			t.Errorf("node %s has command %v; a gate without its package.json script is unavailable", gate.ID, gate.Command)
		}
	}
	if node[4].Command[2] != "--silent" || node[4].Command[3] != "test" {
		t.Errorf("node unit = %v", node[4].Command)
	}
	for _, gate := range Builtin().Defaults("", Repo{}) {
		if gate.Available() != (gate.ID == "ac-tests" || gate.ID == "contract" || gate.ID == "migration" || gate.ID == "review") {
			t.Errorf("an unknown language has no default commands: %+v", gate)
		}
	}
}

func TestDetect(t *testing.T) {
	for files, want := range map[string]string{"go.mod,main.go": Go, "package.json": Node, "README.md": "", "go.mod,package.json": Go} {
		if got := Builtin().Detect(strings.Split(files, ",")); got != want {
			t.Errorf("%s: %q, want %q", files, got, want)
		}
	}
}

// TestLanguageTable (M5.5-plan task 3): moving Go's commands into the table changes nothing, and
// each option says how its output is read.
func TestLanguageTable(t *testing.T) {
	formats := map[string]string{}
	for _, g := range Builtin().Defaults(Go, Repo{}) {
		formats[g.ID] = g.Format
	}
	want := map[string]string{"format": FormatExit, "lint": FormatLintLines, "build": FormatExit, "types": FormatExit, "unit": FormatGoTest,
		"coverage": FormatGoCover, "security-scan": FormatGosec, "complexity": FormatExit, "mutation": FormatExit, "performance": FormatExit,
		"ac-tests": "", "contract": "", "migration": "", "review": ""}
	for id, f := range want {
		if formats[id] != f {
			t.Errorf("go %s format %q, want %q", id, formats[id], f)
		}
	}
	node := Builtin().Defaults(Node, Repo{Scripts: map[string]bool{"lint": true, "test": true}})
	if node[1].Format != FormatLintLines || node[4].Format != FormatExit {
		t.Errorf("node lint and unit formats: %+v %+v", node[1], node[4])
	}
}

// TestLanguageOverride: gates.yaml's languages add a language (tried first) or replace a known
// language's options gate by gate; they can name only a command and a format the gate can judge.
func TestLanguageOverride(t *testing.T) {
	py := Language{ID: "py-custom", Detect: []string{"pyproject.toml"}, Gates: map[string][]Option{
		"unit": {{Command: []string{"pytest"}, Format: FormatExit}},
		"lint": {{Command: []string{"ruff", "check"}, Format: FormatLintLines, When: When{Bin: "ruff"}}, {Command: []string{"flake8"}, Format: FormatLintLines}},
	}}
	goFormat := Language{ID: Go, Gates: map[string][]Option{"format": {{Command: []string{"gofumpt", "-l", "."}, Format: FormatExit}}}}
	table, err := Builtin().With([]Language{py, goFormat})
	if err != nil {
		t.Fatal(err)
	}
	if got := table.Detect([]string{"pyproject.toml", "package.json"}); got != "py-custom" {
		t.Errorf("a configured language is tried first: %q", got)
	}
	g := table.Defaults("py-custom", Repo{})
	if g[4].Command[0] != "pytest" || g[1].Command[0] != "flake8" || len(g[0].Command) != 0 {
		t.Errorf("python options, the first whose condition holds: %+v", g[:5])
	}
	if g := table.Defaults("py-custom", Repo{Bins: map[string]bool{"ruff": true}}); g[1].Command[0] != "ruff" {
		t.Errorf("ruff when installed: %+v", g[1])
	}
	gg := table.Defaults(Go, Repo{})
	if gg[0].Command[0] != "gofumpt" || gg[4].Format != FormatGoTest || table.Detect([]string{"go.mod"}) != Go {
		t.Errorf("only the named gate of a known language changes: %+v %+v", gg[0], gg[4])
	}
	if g := table.Defaults(Node, Repo{Scripts: map[string]bool{"test": true}, Deps: map[string]bool{"jest": true}}); g[4].Command[3] != "test" {
		t.Errorf("node unchanged: %+v", g[4])
	}
	for _, bad := range []Language{
		{ID: "x", Gates: map[string][]Option{"review": {{Command: []string{"true"}, Format: FormatExit}}}},
		{ID: "x", Gates: map[string][]Option{"nope": {{Command: []string{"true"}, Format: FormatExit}}}},
		{ID: "x", Gates: map[string][]Option{"unit": {{Format: FormatExit}}}},
		{ID: "x", Gates: map[string][]Option{"coverage": {{Command: []string{"cov"}, Format: FormatExit}}}},
	} {
		if _, err := Builtin().With([]Language{bad}); err == nil {
			t.Errorf("must refuse %+v", bad)
		}
	}
	if g := (Table{{ID: "dep", Detect: []string{"x"}, Gates: map[string][]Option{"unit": {{Command: []string{"t"}, Format: FormatExit, When: When{Dep: "jest"}}}}}}).Defaults("dep", Repo{Deps: map[string]bool{"jest": true}}); g[4].Command[0] != "t" {
		t.Errorf("a dependency condition: %+v", g[4])
	}
}

// TestInstallFor (M5.5-plan task 6): the lockfile picks the install, frozen and with scripts off;
// no lockfile, no install; a configured install replaces the built-in one and needs steps.
func TestInstallFor(t *testing.T) {
	files := func(f ...string) Repo {
		r := Repo{Files: map[string]bool{}}
		for _, x := range f {
			r.Files[x] = true
		}
		return r
	}
	b := Builtin()
	for _, tt := range []struct {
		lang  string
		repo  Repo
		first string
	}{
		{Node, files("package.json", "package-lock.json"), "npm ci --ignore-scripts --no-audit --no-fund"},
		{Node, files("package.json", "pnpm-lock.yaml"), "pnpm install --frozen-lockfile --ignore-scripts"},
		{Node, files("package.json", "yarn.lock"), "yarn install --frozen-lockfile --ignore-scripts"},
		{Node, files("package.json"), ""},
		{Python, files("pyproject.toml", "uv.lock"), "uv sync --frozen"},
		{Python, files("pyproject.toml", "poetry.lock"), "poetry install --no-root --sync --no-interaction"},
		{Python, files("requirements.txt", "requirements-dev.txt"), "python3 -m venv .venv"},
		{Go, files("go.mod"), ""},
		{"", files(), ""},
	} {
		steps := b.InstallFor(tt.lang, tt.repo)
		got := ""
		if len(steps) > 0 {
			got = strings.Join(steps[0], " ")
		}
		if got != tt.first {
			t.Errorf("%s %v: %q, want %q", tt.lang, tt.repo.Files, got, tt.first)
		}
	}
	if s := b.InstallFor(Python, files("requirements.txt")); len(s) != 2 || strings.Join(s[1], " ") != ".venv/bin/pip install --no-input -r requirements.txt" {
		t.Errorf("a venv, then the pinned requirements: %v", s)
	}
	own := Language{ID: Node, Install: []Install{{When: When{File: "package.json"}, Steps: [][]string{{"npm", "ci"}}}}}
	table, err := b.With([]Language{own})
	if err != nil || strings.Join(table.InstallFor(Node, files("package.json"))[0], " ") != "npm ci" {
		t.Errorf("a configured install replaces the built-in: %v %v", table.InstallFor(Node, files("package.json")), err)
	}
	if table.Detect([]string{"pyproject.toml"}) != Python {
		t.Error("python is detected from pyproject.toml")
	}
	for _, bad := range []Language{{ID: "x", Install: []Install{{}}}, {ID: "x", Install: []Install{{Steps: [][]string{{}}}}}} {
		if _, err := b.With([]Language{bad}); err == nil {
			t.Errorf("must refuse %+v", bad)
		}
	}
}

// TestNodeGateCommands (M5.5-plan task 7): the repo's own tools with fixed report formats come
// first, its scripts after; a runner gives coverage only when it can write lcov.
func TestNodeGateCommands(t *testing.T) {
	set := func(xs ...string) map[string]bool {
		m := map[string]bool{}
		for _, x := range xs {
			m[x] = true
		}
		return m
	}
	cmds := func(r Repo) map[string]string {
		out := map[string]string{}
		for _, g := range Builtin().Defaults(Node, r) {
			if len(g.Command) > 0 {
				out[g.ID] = strings.Join(g.Command, " ") + " [" + g.Format + "]"
			}
		}
		return out
	}
	jest := cmds(Repo{Bins: set("jest", "eslint", "prettier", "tsc"), Files: set("tsconfig.json")})
	for id, want := range map[string]string{
		"format":     "node_modules/.bin/prettier --list-different . [exit]",
		"lint":       "node_modules/.bin/eslint --format json . [eslint-json]",
		"build":      "node_modules/.bin/tsc --noEmit -p . [exit]",
		"types":      "node_modules/.bin/tsc --noEmit -p . [exit]",
		"unit":       "node_modules/.bin/jest --ci --json --outputFile={profile} [jest-json]",
		"coverage":   "node_modules/.bin/jest --ci --coverage --coverageReporters=lcovonly --coverageDirectory={profile-dir} [lcov]",
		"complexity": "node_modules/.bin/eslint --format json --no-inline-config --rule complexity: [error, 15] --rule max-lines-per-function: [error, 80] . [eslint-json]",
	} {
		if jest[id] != want {
			t.Errorf("jest repo %s: %q, want %q", id, jest[id], want)
		}
	}
	for _, tc := range []struct {
		name string
		repo Repo
		gate string
		want string
	}{
		{"vitest unit", Repo{Bins: set("vitest")}, "unit", "node_modules/.bin/vitest run --reporter=junit --outputFile={profile} [junit]"},
		{"vitest coverage", Repo{Bins: set("vitest"), Deps: set("@vitest/coverage-v8")}, "coverage",
			"node_modules/.bin/vitest run --coverage.enabled --coverage.reporter=lcovonly --coverage.reportsDirectory={profile-dir} [lcov]"},
		{"vitest without its coverage package", Repo{Bins: set("vitest")}, "coverage", ""},
		{"the build script first", Repo{Bins: set("tsc"), Files: set("tsconfig.json"), Scripts: set("build")}, "build", "npm run --silent build [exit]"},
		{"the typecheck script first", Repo{Scripts: set("typecheck")}, "types", "npm run --silent typecheck [exit]"},
		{"node:test unit", Repo{Scripts: set("test"), ScriptBodies: map[string]string{"test": "node --test test/"}}, "unit", "node --test --test-reporter=junit --test-reporter-destination={profile} [junit]"},
		{"node:test coverage", Repo{Scripts: set("test"), ScriptBodies: map[string]string{"test": "node --test"}}, "coverage",
			"node --test --experimental-test-coverage --test-reporter=lcov --test-reporter-destination={profile} [lcov]"},
		{"an unknown runner: the script", Repo{Scripts: set("test"), ScriptBodies: map[string]string{"test": "mocha"}}, "unit", "npm run --silent test [exit]"},
		{"an unknown runner: no coverage", Repo{Scripts: set("test"), ScriptBodies: map[string]string{"test": "mocha"}}, "coverage", ""},
		{"the lint script", Repo{Scripts: set("lint")}, "lint", "npm run --silent lint [lint-lines]"},
		{"no security plugin, no SAST", Repo{Bins: set("eslint")}, "security-scan", ""},
	} {
		if got := cmds(tc.repo)[tc.gate]; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestSecurityAndAudit (M5.5-plan task 8): the SAST command is the repo's ESLint with the security
// rules when the plugin is installed; each language has its own dependency audit.
func TestSecurityAndAudit(t *testing.T) {
	r := Repo{Bins: map[string]bool{"eslint": true}, Deps: map[string]bool{"eslint-plugin-security": true}, Files: map[string]bool{"package-lock.json": true}}
	sec := Builtin().Defaults(Node, r)[6]
	cmd := strings.Join(sec.Command, " ")
	if sec.ID != "security-scan" || sec.Format != FormatESLint || !strings.Contains(cmd, "--rule security/detect-child-process: error") || strings.Contains(cmd, "detect-object-injection") {
		t.Errorf("node SAST: %+v", sec)
	}
	for _, tt := range []struct {
		lang string
		repo Repo
		want string
	}{
		{Go, Repo{}, "govulncheck ./... [govulncheck]"},
		{Node, r, "npm audit --json [npm-audit]"},
		{Node, Repo{Files: map[string]bool{"yarn.lock": true}}, ""},
		{"", Repo{}, ""},
	} {
		got := ""
		if a, ok := Builtin().AuditFor(tt.lang, tt.repo); ok {
			got = strings.Join(a.Command, " ") + " [" + a.Format + "]"
		}
		if got != tt.want {
			t.Errorf("%s audit %q, want %q", tt.lang, got, tt.want)
		}
	}
	if _, err := Builtin().With([]Language{{ID: "x", Audit: []Option{{Command: []string{"a"}, Format: FormatExit}}}}); err == nil {
		t.Error("an audit's format must be an audit format")
	}
	own, err := Builtin().With([]Language{{ID: Node, Audit: []Option{{Command: []string{"pnpm", "audit", "--json"}, Format: FormatNpmAudit}}}})
	if a, ok := own.AuditFor(Node, Repo{}); err != nil || !ok || a.Command[0] != "pnpm" {
		t.Errorf("a configured audit replaces the built-in: %+v %v", a, err)
	}
}

// TestPythonGateCommands (M5.5-plan task 10): every gate from the worktree's .venv, with ruff's
// concise lines, mypy's errors as lines, pytest's JUnit and pytest-cov's lcov.
func TestPythonGateCommands(t *testing.T) {
	bins := map[string]bool{"ruff": true, "mypy": true, "pytest": true, "coverage": true, "python": true, "pip-audit": true}
	got := map[string]string{}
	for _, g := range Builtin().Defaults(Python, Repo{Bins: bins}) {
		if len(g.Command) > 0 {
			got[g.ID] = strings.Join(g.Command, " ") + " [" + g.Format + "]"
		}
	}
	for id, want := range map[string]string{
		"format":        ".venv/bin/ruff format --check --quiet . [exit]",
		"lint":          ".venv/bin/ruff check --output-format concise --no-fix . [lint-lines]",
		"build":         ".venv/bin/python -m compileall -q -x (^|/)\\.venv/ . [exit]",
		"types":         ".venv/bin/mypy --no-error-summary --hide-error-context . [lint-lines]",
		"unit":          ".venv/bin/pytest -q --junitxml={profile} [junit]",
		"coverage":      ".venv/bin/pytest -q --cov=. --cov-report=lcov:{profile} [lcov]",
		"complexity":    ".venv/bin/ruff check --output-format concise --no-fix --select C901,PLR0915 --config lint.mccabe.max-complexity = 15 --config lint.pylint.max-statements = 80 . [lint-lines]",
		"security-scan": ".venv/bin/ruff check --output-format concise --no-fix --select S . [lint-lines]",
	} {
		if got[id] != want {
			t.Errorf("%s: %q, want %q", id, got[id], want)
		}
	}
	if a, ok := Builtin().AuditFor(Python, Repo{Bins: bins}); !ok || a.Format != FormatPipAudit {
		t.Errorf("python audit: %+v", a)
	}
	if g := Builtin().Defaults(Python, Repo{}); len(g[4].Command) != 0 {
		t.Errorf("no .venv yet: no commands: %+v", g[4])
	}
}

func TestFindingsAgainstBaseline(t *testing.T) {
	base := "main.go:14:12: G114: Use of net/http serve function (gosec)\n1 issues:\n* gosec: 1\n"
	now := "main.go:20:12: G114: Use of net/http serve function (gosec)\napi/a.go:3:1: exported func X should have comment (revive)\n2 issues:\n"
	got := NewLines(base, now)
	if len(got) != 1 || !strings.Contains(got[0], "api/a.go") {
		t.Errorf("only the new finding counts, line moves do not: %q", got)
	}
	twice := "main.go:14:12: G114: Use of net/http serve function (gosec)\nmain.go:30:12: G114: Use of net/http serve function (gosec)\n"
	if got := NewLines(base, twice); len(got) != 1 {
		t.Errorf("a second identical finding is new: %q", got)
	}
}

func TestDisableComments(t *testing.T) {
	added := "x := 1\nfoo() //nolint:errcheck // fine\n/* eslint-disable */\n// eslint-disable-next-line no-console\nnolintAnything := 2\n"
	if got := DisableComments(added); len(got) != 3 {
		t.Errorf("%q", got)
	}
}

const goTestJSON = `{"Action":"run","Package":"shop/users/api","Test":"TestA"}
{"Action":"pass","Package":"shop/users/api","Test":"TestA"}
{"Action":"run","Package":"shop/users/api","Test":"TestB"}
{"Action":"fail","Package":"shop/users/api","Test":"TestB"}
{"Action":"skip","Package":"shop/users/api","Test":"TestC"}
{"Action":"pass","Package":"shop/users/api","Test":"TestD/sub"}
{"Action":"fail","Package":"shop/users/api"}
{"Action":"output","Package":"shop/users/bad","Output":"build failed"}
{"Action":"fail","Package":"shop/users/bad"}
not json
`

func TestParseGoTest(t *testing.T) {
	r := ParseGoTest(goTestJSON)
	if r.Tests["shop/users/api TestA"] != Pass || r.Tests["shop/users/api TestB"] != Fail || r.Tests["shop/users/api TestC"] != Skip || r.Tests["shop/users/api TestD/sub"] != Pass {
		t.Errorf("%+v", r.Tests)
	}
	if strings.Join(r.BrokenPackages, ",") != "shop/users/bad" {
		t.Errorf("a package that fails with no failing test is broken: %v", r.BrokenPackages)
	}
}

func TestCompareTests(t *testing.T) {
	base := TestRun{Tests: map[string]string{"p TestOld": Fail, "p TestKeep": Pass, "p TestGone": Pass, "p TestSkipped": Pass, "p TestFlip": Pass}}
	now := TestRun{Tests: map[string]string{"p TestOld": Fail, "p TestKeep": Pass, "p TestSkipped": Skip, "p TestFlip": Fail, "p TestNew": Fail}, BrokenPackages: []string{"q"}}
	v := CompareTests(base, now)
	if strings.Join(v.Regressed, ",") != "p TestFlip" || strings.Join(v.NewFailing, ",") != "p TestNew" ||
		strings.Join(v.Deleted, ",") != "p TestGone" || strings.Join(v.Skipped, ",") != "p TestSkipped" ||
		strings.Join(v.BaseFailing, ",") != "p TestOld" || strings.Join(v.Broken, ",") != "q" {
		t.Errorf("%+v", v)
	}
	if v.Green() {
		t.Error("not green")
	}
	if !CompareTests(base, TestRun{Tests: map[string]string{"p TestOld": Fail, "p TestKeep": Pass, "p TestGone": Pass, "p TestSkipped": Pass, "p TestFlip": Pass}}).Green() {
		t.Error("only base failures: green")
	}
}

func TestSplitTestID(t *testing.T) {
	pkg, name := SplitTestID("shop/users/api TestD/sub")
	if pkg != "shop/users/api" || name != "TestD/sub" {
		t.Errorf("%q %q", pkg, name)
	}
	if RunPattern("TestD/sub") != "^TestD$/^sub$" || RunPattern("TestA") != "^TestA$" {
		t.Errorf("%q %q", RunPattern("TestD/sub"), RunPattern("TestA"))
	}
}
