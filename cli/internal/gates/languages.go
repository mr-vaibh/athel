package gates

import (
	"fmt"
	"slices"
	"strings"
)

// Output formats: how Athel reads what a gate command prints or writes (M5.5-plan task 3).
// Each pass criterion accepts the formats it can judge; a language's table names one per gate.
const (
	FormatExit      = "exit"         // only the exit code (and, for no-output, the output's absence)
	FormatGoTest    = "go-test-json" // `go test -json`: per-test results
	FormatGoCover   = "go-cover"     // a Go cover profile at the profile placeholder
	FormatLintLines = "lint-lines"   // one finding per line, `path:line[:col]: message`
	FormatGosec     = "gosec"        // golangci-lint's gosec lines
	FormatJUnit     = "junit"        // a JUnit XML report: per-test results
	FormatJestJSON  = "jest-json"    // Jest's --json report: per-test results
	FormatLCOV      = "lcov"         // an lcov tracefile: line coverage
	FormatESLint    = "eslint-json"  // `eslint --format json`: findings, compared as lint lines
	FormatGovulnchk = "govulncheck"  // govulncheck's text report: advisories (an audit)
	FormatNpmAudit  = "npm-audit"    // `npm audit --json`: advisories (an audit)
	FormatPipAudit  = "pip-audit"    // `pip-audit --format json`: advisories (an audit)
)

// auditFormats are the formats a dependency audit can be read in.
var auditFormats = []string{FormatGovulnchk, FormatNpmAudit, FormatPipAudit}

// formatsFor are the formats each pass criterion can judge.
var formatsFor = map[string][]string{
	NoOutput: {FormatExit},
	// a type checker's errors as lint lines: only errors new against the baseline fail (doc 06:
	// "zero new type errors").
	ExitZero:    {FormatExit, FormatLintLines},
	NewFindings: {FormatLintLines, FormatESLint},
	Complexity:  {FormatESLint, FormatLintLines},
	Tests:       {FormatGoTest, FormatJUnit, FormatJestJSON, FormatExit},
	Coverage:    {FormatGoCover, FormatLCOV},
	Security:    {FormatGosec, FormatESLint, FormatLintLines},
}

// When narrows an option to repos that have what its command needs; every field set must hold.
type When struct {
	Script string `yaml:"script,omitempty" json:"script,omitempty"` // a package.json script
	Dep    string `yaml:"dep,omitempty" json:"dep,omitempty"`       // a dependency or dev dependency
	Bin    string `yaml:"bin,omitempty" json:"bin,omitempty"`       // an executable in node_modules/.bin
	File   string `yaml:"file,omitempty" json:"file,omitempty"`     // a top-level file, such as a lockfile
	// Contains narrows Script to a script whose body holds this text (`node --test`).
	Contains string `yaml:"contains,omitempty" json:"contains,omitempty"`
}

// Option is one way to run a gate in a language. A gate's options are tried in order; the first
// whose When holds is used, and none means the gate is unavailable (doc 06).
type Option struct {
	Command []string `yaml:"command,omitempty" json:"command,omitempty"`
	Format  string   `yaml:"format" json:"format"`
	When    When     `yaml:"when,omitempty" json:"when,omitempty"`
	builtin bool     // computed by Athel's own Go analysis; never set from configuration
}

// Language is how Athel recognises a repo's language and runs each gate there. Pass criteria,
// stages and waiver rules are doc 06's and stay out of the table, so a language can only say how
// to measure, never how strictly.
type Language struct {
	ID      string              `yaml:"id" json:"id"`
	Detect  []string            `yaml:"detect" json:"detect"` // top-level files, any of which marks the language
	Gates   map[string][]Option `yaml:"gates" json:"gates"`
	Install []Install           `yaml:"install,omitempty" json:"install,omitempty"`
	// Audit lists the repo's dependencies' known vulnerabilities, for the security gate when a
	// task changes a dependency (doc 06: no new vulnerable dependency).
	Audit []Option `yaml:"audit,omitempty" json:"audit,omitempty"`
}

// Install is how a fresh worktree gets the repo's dependencies, so its own tools can run: the
// first entry whose condition holds (usually a lockfile) gives the steps, run in order. Only the
// lockfile's exact versions are installed and install scripts do not run (M5.5-plan G7, owner's
// Q1); the commands still pass the policy check.
type Install struct {
	When  When       `yaml:"when" json:"when"`
	Steps [][]string `yaml:"steps" json:"steps"`
}

// Repo is what the options' conditions look at in a worktree.
type Repo struct {
	Scripts, Deps, Bins, Files map[string]bool
	ScriptBodies               map[string]string
}

func (w When) holds(r Repo) bool {
	return (w.Script == "" || r.Scripts[w.Script]) && (w.Dep == "" || r.Deps[w.Dep]) && (w.Bin == "" || r.Bins[w.Bin]) &&
		(w.File == "" || r.Files[w.File]) && (w.Contains == "" || strings.Contains(r.ScriptBodies[w.Script], w.Contains))
}

// Table is the languages Athel knows, tried in order by Detect.
type Table []Language

// Builtin is Athel's own table: Go with its built-in commands and analysis, and Node through the
// repo's package.json scripts.
func Builtin() Table {
	golang := Language{ID: Go, Detect: []string{"go.mod"}, Gates: map[string][]Option{
		// golangci-lint may run in several worktrees at once, which it refuses unless asked.
		"format":        {{Command: []string{"gofmt", "-l", "."}, Format: FormatExit}},
		"lint":          {{Command: []string{"golangci-lint", "run", "--allow-parallel-runners", "./..."}, Format: FormatLintLines}},
		"build":         {{Command: []string{"go", "build", "./..."}, Format: FormatExit}},
		"types":         {{Command: []string{"go", "vet", "./..."}, Format: FormatExit}},
		"unit":          {{Command: []string{"go", "test", "-json", "-count=1", "./..."}, Format: FormatGoTest}},
		"coverage":      {{Command: []string{"go", "test", "-count=1", "-coverprofile=" + ProfilePlaceholder, "./..."}, Format: FormatGoCover}},
		"security-scan": {{Command: []string{"golangci-lint", "run", "--allow-parallel-runners", "--enable-only", "gosec", "./..."}, Format: FormatGosec}},
		"complexity":    {{Format: FormatExit, builtin: true}},
		"mutation":      {{Format: FormatExit, builtin: true}},
		"performance":   {{Format: FormatExit, builtin: true}},
	}, Audit: []Option{{Command: []string{"govulncheck", "./..."}, Format: FormatGovulnchk}}}
	node := Language{ID: Node, Detect: []string{"package.json"}, Gates: map[string][]Option{}, Install: []Install{
		{When: When{File: "package-lock.json"}, Steps: [][]string{{"npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund"}}},
		{When: When{File: "npm-shrinkwrap.json"}, Steps: [][]string{{"npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund"}}},
		{When: When{File: "pnpm-lock.yaml"}, Steps: [][]string{{"pnpm", "install", "--frozen-lockfile", "--ignore-scripts"}}},
		{When: When{File: "yarn.lock"}, Steps: [][]string{{"yarn", "install", "--frozen-lockfile", "--ignore-scripts"}}},
	}}
	node.Gates = nodeGates()
	node.Audit = []Option{{Command: []string{"npm", "audit", "--json"}, Format: FormatNpmAudit, When: When{File: "package-lock.json"}}}
	venv := func(req string) Install {
		return Install{When: When{File: req}, Steps: [][]string{{"python3", "-m", "venv", ".venv"}, {".venv/bin/pip", "install", "--no-input", "-r", req}}}
	}
	python := Language{ID: Python, Detect: []string{"pyproject.toml", "setup.py", "requirements.txt"}, Gates: pythonGates(), Audit: []Option{
		{Command: []string{".venv/bin/pip-audit", "--format", "json", "--progress-spinner", "off"}, Format: FormatPipAudit, When: When{Bin: "pip-audit"}},
	}, Install: []Install{
		// uv and Poetry put the environment in the worktree's .venv (UV_PROJECT_ENVIRONMENT and
		// POETRY_VIRTUALENVS_IN_PROJECT, set by the CLI).
		{When: When{File: "uv.lock"}, Steps: [][]string{{"uv", "sync", "--frozen"}}},
		{When: When{File: "poetry.lock"}, Steps: [][]string{{"poetry", "install", "--no-root", "--sync", "--no-interaction"}}},
		venv("requirements-dev.txt"), venv("requirements.txt"),
	}}
	return Table{golang, node, python}
}

// nodeGates are a Node repo's gates (M5.5-plan task 7): the repo's own tools from
// node_modules/.bin with fixed report formats first, its package.json scripts (judged by exit
// code) after. Doc 06's complexity limits (15, 80 lines) are ESLint core rules, so no plugin is
// needed; inline disables are ignored there so they cannot hide a breach.
func nodeGates() map[string][]Option {
	bin := func(tool string, args ...string) []string {
		return append([]string{"node_modules/.bin/" + tool}, args...)
	}
	script := func(name, format string) Option {
		return Option{Command: []string{"npm", "run", "--silent", name}, Format: format, When: When{Script: name}}
	}
	nodeTest := When{Script: "test", Contains: "node --test"}
	tsc := Option{Command: bin("tsc", "--noEmit", "-p", "."), Format: FormatExit, When: When{Bin: "tsc", File: "tsconfig.json"}}
	return map[string][]Option{
		"format": {{Command: bin("prettier", "--list-different", "."), Format: FormatExit, When: When{Bin: "prettier"}}, script("format:check", FormatExit)},
		"lint":   {{Command: bin("eslint", "--format", "json", "."), Format: FormatESLint, When: When{Bin: "eslint"}}, script("lint", FormatLintLines)},
		"build":  {script("build", FormatExit), tsc},
		"types":  {script("typecheck", FormatExit), tsc},
		"unit": {
			{Command: bin("jest", "--ci", "--json", "--outputFile="+ProfilePlaceholder), Format: FormatJestJSON, When: When{Bin: "jest"}},
			{Command: bin("vitest", "run", "--reporter=junit", "--outputFile="+ProfilePlaceholder), Format: FormatJUnit, When: When{Bin: "vitest"}},
			{Command: []string{"node", "--test", "--test-reporter=junit", "--test-reporter-destination=" + ProfilePlaceholder}, Format: FormatJUnit, When: nodeTest},
			script("test", FormatExit),
		},
		"coverage": {
			{Command: bin("jest", "--ci", "--coverage", "--coverageReporters=lcovonly", "--coverageDirectory="+ProfileDirPlaceholder), Format: FormatLCOV, When: When{Bin: "jest"}},
			{Command: bin("vitest", "run", "--coverage.enabled", "--coverage.reporter=lcovonly", "--coverage.reportsDirectory="+ProfileDirPlaceholder), Format: FormatLCOV, When: When{Bin: "vitest", Dep: "@vitest/coverage-v8"}},
			{Command: []string{"node", "--test", "--experimental-test-coverage", "--test-reporter=lcov", "--test-reporter-destination=" + ProfilePlaceholder}, Format: FormatLCOV, When: nodeTest},
		},
		"complexity":    {{Command: bin("eslint", "--format", "json", "--no-inline-config", "--rule", "complexity: [error, 15]", "--rule", "max-lines-per-function: [error, 80]", "."), Format: FormatESLint, When: When{Bin: "eslint"}}},
		"security-scan": {{Command: securityESLint(bin), Format: FormatESLint, When: When{Bin: "eslint", Dep: "eslint-plugin-security"}}},
	}
}

// pythonGates are a Python repo's gates (M5.5-plan task 10), from the worktree's .venv, which
// the install step makes (ADR 045). ruff's concise output is already lint lines; its S rules are
// Bandit's checks; doc 06's 80-line limit has no ruff rule, so a function's statements (PLR0915)
// stand in for its lines (ADR 048).
func pythonGates() map[string][]Option {
	venv := func(tool string, args ...string) []string { return append([]string{".venv/bin/" + tool}, args...) }
	ruff := func(args ...string) []string {
		return venv("ruff", append([]string{"check", "--output-format", "concise", "--no-fix"}, args...)...)
	}
	on := func(tool string) When { return When{Bin: tool} }
	return map[string][]Option{
		"format": {{Command: venv("ruff", "format", "--check", "--quiet", "."), Format: FormatExit, When: on("ruff")}},
		"lint":   {{Command: ruff("."), Format: FormatLintLines, When: on("ruff")}},
		"build":  {{Command: venv("python", "-m", "compileall", "-q", "-x", `(^|/)\.venv/`, "."), Format: FormatExit, When: on("python")}},
		"types":  {{Command: venv("mypy", "--no-error-summary", "--hide-error-context", "."), Format: FormatLintLines, When: on("mypy")}},
		"unit":   {{Command: venv("pytest", "-q", "--junitxml="+ProfilePlaceholder), Format: FormatJUnit, When: on("pytest")}},
		"coverage": {{Command: venv("pytest", "-q", "--cov=.", "--cov-report=lcov:"+ProfilePlaceholder), Format: FormatLCOV,
			When: When{Bin: "coverage"}}},
		"complexity": {{Command: ruff("--select", "C901,PLR0915", "--config", "lint.mccabe.max-complexity = 15",
			"--config", "lint.pylint.max-statements = 80", "."), Format: FormatLintLines, When: on("ruff")}},
		"security-scan": {{Command: ruff("--select", "S", "."), Format: FormatLintLines, When: on("ruff")}},
	}
}

// SecurityRules are eslint-plugin-security's rules the security gate turns on (owner's Q2): the
// ones that point at a real flaw. detect-object-injection and detect-non-literal-fs-filename
// flag most dynamic code and stay with the repo's own config (ADR 046).
var SecurityRules = []string{"security/detect-eval-with-expression", "security/detect-child-process", "security/detect-non-literal-require",
	"security/detect-unsafe-regex", "security/detect-non-literal-regexp", "security/detect-buffer-noassert", "security/detect-new-buffer",
	"security/detect-pseudoRandomBytes", "security/detect-disable-mustache-escape", "security/detect-no-csrf-before-method-override",
	"security/detect-possible-timing-attacks", "security/detect-bidi-characters"}

// securityESLint runs the repo's ESLint, whose config loads the plugin, with those rules on.
func securityESLint(bin func(string, ...string) []string) []string {
	args := []string{"--format", "json", "--no-inline-config"}
	for _, r := range SecurityRules {
		args = append(args, "--rule", r+": error")
	}
	return bin("eslint", append(args, ".")...)
}

// AuditFor is the dependency audit for a repo in lang; ok is false when it has none.
func (t Table) AuditFor(lang string, repo Repo) (Option, bool) {
	if i := slices.IndexFunc(t, func(l Language) bool { return l.ID == lang }); i >= 0 {
		for _, o := range t[i].Audit {
			if o.When.holds(repo) {
				return o, true
			}
		}
	}
	return Option{}, false
}

// InstallFor is the install steps for a repo in lang, or none: a language with no install, or a
// repo with none of its lockfiles.
func (t Table) InstallFor(lang string, repo Repo) [][]string {
	in, _ := t.install(lang, repo)
	return in.Steps
}

// install is the install entry a repo in lang uses; ok is false when there is none.
func (t Table) install(lang string, repo Repo) (Install, bool) {
	if i := slices.IndexFunc(t, func(l Language) bool { return l.ID == lang }); i >= 0 {
		for _, in := range t[i].Install {
			if in.When.holds(repo) {
				return in, true
			}
		}
	}
	return Install{}, false
}

// InstallKey names an install: its lockfile and steps. When the key is unchanged, the
// dependencies already in the worktree are the ones the lockfile pins.
func (t Table) InstallKey(lang string, repo Repo) (file string, steps [][]string, ok bool) {
	in, ok := t.install(lang, repo)
	return in.When.File, in.Steps, ok
}

// Detect is a repo's language from its top-level files: the first language in the table with
// one of its files, or "".
func (t Table) Detect(files []string) string {
	for _, l := range t {
		if slices.ContainsFunc(l.Detect, func(f string) bool { return slices.Contains(files, f) }) {
			return l.ID
		}
	}
	return ""
}

// Defaults are doc 06's gates for a repo in lang, each with the first of the language's options
// the repo can run. A gate with no such option is unavailable; a language the table does not
// know has only Athel's language-neutral checks.
func (t Table) Defaults(lang string, repo Repo) []Gate {
	var opts map[string][]Option
	if i := slices.IndexFunc(t, func(l Language) bool { return l.ID == lang }); i >= 0 {
		opts = t[i].Gates
	}
	out := make([]Gate, 0, len(defaultGates))
	for _, g := range defaultGates {
		for _, o := range opts[g.ID] {
			if o.When.holds(repo) {
				g.Command, g.Format, g.Builtin = o.Command, o.Format, g.Builtin || o.builtin
				break
			}
		}
		out = append(out, g)
	}
	return out
}

// With adds a configuration's languages (gates.yaml `languages:`): a language Athel already knows
// gets the named gates' options replaced, keeping the others; a new language is tried first. Each
// option must name a command and a format its gate's pass criterion can judge, and only gates
// that run a command may be given one.
func (t Table) With(extra []Language) (Table, error) {
	out := slices.Clone(t)
	for _, l := range extra {
		if err := checkLanguage(l); err != nil {
			return nil, err
		}
		i := slices.IndexFunc(out, func(k Language) bool { return k.ID == l.ID })
		if i < 0 {
			out = append(Table{l}, out...)
			continue
		}
		merged := Language{ID: l.ID, Detect: out[i].Detect, Gates: map[string][]Option{}, Install: out[i].Install, Audit: out[i].Audit}
		if l.Install != nil {
			merged.Install = l.Install
		}
		if l.Audit != nil {
			merged.Audit = l.Audit
		}
		for g, o := range out[i].Gates {
			merged.Gates[g] = o
		}
		for g, o := range l.Gates {
			merged.Gates[g] = o
		}
		if len(l.Detect) > 0 {
			merged.Detect = l.Detect
		}
		out[i] = merged
	}
	return out, nil
}

func checkLanguage(l Language) error {
	for _, a := range l.Audit {
		if len(a.Command) == 0 || !slices.Contains(auditFormats, a.Format) {
			return fmt.Errorf("language %s: an audit needs a command and one of the formats %v", l.ID, auditFormats)
		}
	}
	for _, in := range l.Install {
		if len(in.Steps) == 0 || slices.ContainsFunc(in.Steps, func(s []string) bool { return len(s) == 0 }) {
			return fmt.Errorf("language %s: an install entry needs steps, each a command", l.ID)
		}
	}
	for id, opts := range l.Gates {
		i := slices.IndexFunc(defaultGates, func(g Gate) bool { return g.ID == id })
		if i < 0 || defaultGates[i].Builtin {
			return fmt.Errorf("language %s: %s is not a gate that runs a command", l.ID, id)
		}
		for _, o := range opts {
			if len(o.Command) == 0 {
				return fmt.Errorf("language %s, gate %s: an option needs a command", l.ID, id)
			}
			if !slices.Contains(formatsFor[defaultGates[i].Pass], o.Format) {
				return fmt.Errorf("language %s, gate %s: format %q cannot be judged by %s; use one of %v", l.ID, id, o.Format, defaultGates[i].Pass, formatsFor[defaultGates[i].Pass])
			}
		}
	}
	return nil
}
