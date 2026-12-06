package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	aerr "github.com/mr-vaibh/athel/cli/internal/errors"
	"github.com/mr-vaibh/athel/cli/internal/gates"
)

// goGates is a building change on users, whose base is a small Go module with a passing test,
// with one commit on Athel's branch: a test naming AC-1, the AC its task covers. A scripted
// golangci-lint is on PATH: one old finding always, and a new one when src/bad.go exists.
func goGates(t *testing.T, plan ...string) (*harness, string) {
	t.Helper()
	h, src, git := approvedOnUsersRemote(t, plan...)
	h.exe = athelBinary(t)
	mate := teammate(t, src, git)
	for file, body := range map[string]string{
		"go.mod":        "module example.com/users\n\ngo 1.27\n",
		"main.go":       "package main\n\nfunc main() {}\n",
		"src/a_test.go": "package src\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(mate, file)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mate, file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git(mate, "add", "-A")
	git(mate, "-c", "user.name=Mate", "-c", "user.email=mate@example.invalid", "commit", "-q", "-m", "a Go module")
	git(mate, "push", "-q", "origin", "main")
	fakeGH(t, h, "[]")
	h.mustOK("git", "preflight", "CHG-001", "users")
	h.mustOK("state", "transition", "CHG-001", "--to", "building", "--by", "athel", "--reason", "preflight clear")
	h.stdin = convDoc // the developer's and reviewer's manifests name the repo's conventions
	h.mustOK("conventions", "save", "github.com/acme/users", "-", "--new")
	h.stdin = ""
	bin := t.TempDir()
	lint := "#!/bin/sh\necho 'main.go:1:1: old finding (gosec)'\nif [ -f src/bad.go ]; then echo 'src/bad.go:3:1: new finding (revive)'; fi\n" +
		"if [ -f src/unsafe.go ]; then echo 'src/unsafe.go:5:2: G404: weak random number generator (gosec)'; fi\nexit 1\n"
	vuln := "#!/bin/sh\nif grep -q broken go.sum 2>/dev/null; then echo 'network down' >&2; exit 1; fi\n" +
		"if [ -f toolchain.vuln ]; then printf 'Vulnerability #1: GO-2026-0009\\n  Standard library\\n    Found in: net/http@go1.27.3\\n    Fixed in: net/http@go1.27.4\\n'; fi\n" +
		"if grep -q evil go.sum 2>/dev/null; then printf 'Vulnerability #2: GO-2026-0001\\n  Module: example.com/evil\\n    Found in: example.com/evil@v1.0.0\\n    Fixed in: example.com/evil@v1.0.1\\n'; exit 3; fi\n" +
		"if [ -f toolchain.vuln ]; then exit 3; fi\necho 'No vulnerabilities found.'\n"
	for name, script := range map[string]string{"golangci-lint": lint, "govulncheck": vuln} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cache, err := exec.Command("go", "env", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	h.env["PATH"] = bin + string(os.PathListSeparator) + os.Getenv("PATH")
	h.env["GOCACHE"], h.env["GOFLAGS"], h.env["GOTOOLCHAIN"] = strings.TrimSpace(string(cache)), "-mod=mod", "local"
	tree := filepath.Join(h.root, "repos", "users@CHG-001")
	if out, err := commit(t, h, tree, "src/ac_test.go", "package src\n\nimport \"testing\"\n\n// TestAC1 checks AC-1.\nfunc TestAC1(t *testing.T) {}\n", goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return h, tree
}

func TestGateBaselineAndRun(t *testing.T) {
	h, _ := goGates(t)
	b := h.mustOK("gate", "baseline", "CHG-001", "T-01")["baseline"].(map[string]any)
	if b["tests"].(map[string]any)["tests"].(map[string]any)["example.com/users/src TestA"] != "pass" || !strings.Contains(b["lint"].(string), "old finding") {
		t.Fatalf("baseline = %v", b)
	}
	if again := h.mustOK("gate", "baseline", "CHG-001", "T-01")["baseline"].(map[string]any); again["at"] != b["at"] {
		t.Error("the baseline is taken once")
	}
	run := h.mustOK("gate", "run", "CHG-001", "T-01")
	if run["green"] != true || len(run["results"].([]any)) != 6 {
		t.Fatalf("a clean task is green, with the old lint finding not counted: %v", run)
	}
}

func TestGateRunRed(t *testing.T) {
	h, tree := goGates(t)
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	bad := "package src\nfunc  X(){ //nolint:all\n}\n"
	if out, err := commit(t, h, tree, "src/bad.go", bad, goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := commit(t, h, tree, "src/b_test.go", "package src\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) { t.Fatal(\"no\") }\n", goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	code, env := h.runJSON("gate", "run", "CHG-001", "T-01")
	msg := asJSON(t, env)
	if code != aerr.ExitGate || errCode(env) != string(aerr.GateRed) {
		t.Fatalf("red: %d %v", code, env)
	}
	for _, want := range []string{"format fail", "lint fail: 2 new lint findings or disable comments", "unit fail"} {
		if !strings.Contains(msg, want) {
			t.Errorf("red gates lack %q: %s", want, msg)
		}
	}
	show := h.mustOK("gate", "show", "CHG-001", "T-01")
	runs := show["runs"].([]any)
	last := runs[len(runs)-1].(map[string]any)
	if len(runs) != 1 || last["green"] != false || !strings.Contains(asJSON(t, last), "new failing: example.com/users/src TestB") {
		t.Errorf("evidence: %v", last)
	}
	if _, err := os.Stat(filepath.Join(h.root, ".athel", "changes", "CHG-001", "artifacts", "gates", "T-01", "1-unit.log")); err != nil {
		t.Errorf("gate output kept as evidence: %v", err)
	}
}

func TestGateRefusals(t *testing.T) {
	h, tree := goGates(t)
	if _, env := h.runJSON("gate", "run", "CHG-001", "T-01"); errCode(env) != string(aerr.StateInvalid) || !strings.Contains(asJSON(t, env), "no baseline yet") {
		t.Errorf("a run before the baseline: %v", env)
	}
	if err := os.WriteFile(filepath.Join(tree, "src", "wip.go"), []byte("package src\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, env := h.runJSON("gate", "baseline", "CHG-001", "T-01"); errCode(env) != string(aerr.StateInvalid) || !strings.Contains(asJSON(t, env), "uncommitted changes") {
		t.Errorf("a baseline on an edited worktree: %v", env)
	}
	for _, args := range [][]string{{"gate", "run", "CHG-001", "T-09"}, {"gate", "run", "CHG-001"}, {"gate", "show", "CHG-001", "T-09"}, {"gate", "run", "--stage", "nightly", "CHG-001", "T-01"}} {
		if code, _ := h.runJSON(args...); code == 0 {
			t.Errorf("%v must fail", args)
		}
	}
	early := approvedOnUsers(t)
	if _, env := early.runJSON("gate", "baseline", "CHG-001", "T-01"); errCode(env) != string(aerr.StateInvalid) {
		t.Errorf("before building: %v", env)
	}
}

// TestGateUnavailable: a gate whose tool is missing is unavailable, which is red (doc 06).
func TestGateUnavailable(t *testing.T) {
	h, _ := goGates(t)
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	h.env["PATH"] = filepath.Dir(lookPath(os.Getenv("PATH"), "go")) + string(os.PathListSeparator) + "/usr/bin" + string(os.PathListSeparator) + "/bin"
	_, env := h.runJSON("gate", "run", "CHG-001", "T-01")
	if errCode(env) != string(aerr.GateRed) || !strings.Contains(asJSON(t, env), "lint unavailable: golangci-lint is not installed") {
		t.Errorf("%v", env)
	}
}

// flakyTest is a Go test that counts its runs in counter and fails on the runs listed.
func flakyTest(counter string, failOn ...int) string {
	var cases []string
	for _, n := range failOn {
		cases = append(cases, "n == "+itoa(n))
	}
	return "package src\n\nimport (\n\t\"os\"\n\t\"strconv\"\n\t\"testing\"\n)\n\n" +
		"func TestFlaky(t *testing.T) {\n\tb, _ := os.ReadFile(" + strconvQuote(counter) + ")\n\tn, _ := strconv.Atoi(string(b))\n\tn++\n" +
		"\t_ = os.WriteFile(" + strconvQuote(counter) + ", []byte(strconv.Itoa(n)), 0o600)\n\tif " + strings.Join(cases, " || ") + " {\n\t\tt.Fatal(\"flake\")\n\t}\n}\n"
}

// strconvQuote is s as a Go raw string literal.
func strconvQuote(s string) string { return "`" + s + "`" }

// TestGateFlaky (doc 06 edge case): a test that passes again on a re-run is flaky; it stops
// counting against the task only if it also flakes on the baseline.
func TestGateFlaky(t *testing.T) {
	for name, tc := range map[string]struct {
		failOn []int
		green  bool
		note   string
	}{
		// runs 1–2 the baseline (unit, coverage), run 3 the unit gate, run 4 the re-run, runs 5–7
		// on the baseline checkout
		"flaky only after the change": {[]int{3}, false, "flaky only after this change"},
		"flaky on base too":           {[]int{3, 5}, true, "flaky on base too"},
	} {
		t.Run(name, func(t *testing.T) {
			h, tree := goGates(t)
			counter := filepath.Join(t.TempDir(), "count")
			if out, err := commit(t, h, tree, "src/flaky_test.go", flakyTest(counter, tc.failOn...), goodMsg); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			h.mustOK("gate", "baseline", "CHG-001", "T-01")
			_, env := h.runJSON("gate", "run", "CHG-001", "T-01")
			show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01"))
			if green := errCode(env) == ""; green != tc.green || !strings.Contains(show, tc.note) {
				t.Errorf("green %v, want %v; evidence %s", green, tc.green, show)
			}
		})
	}
}

// TestGateRefusal (ADR 023): only known, local commands that write inside the worktree run.
func TestGateRefusal(t *testing.T) {
	dir := "/ws/repos/users@CHG-001"
	for argv, want := range map[string]string{
		"go test ./...":                       "",
		"gofmt -l .":                          "",
		"curl https://example.invalid/x":      "tier R1",
		"cat .env":                            "secret",
		"xyzzy --frob":                        "does not know",
		"cp a /etc/hosts":                     "outside the worktree",
		"git push origin athel/CHG-001-x":     "push",
		"kubectl --context prod delete pod x": "tier",
	} {
		got := gateRefusal(nil, dir, strings.Fields(argv))
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", argv, got, want)
		}
	}
}

func TestGateNodeDefaults(t *testing.T) {
	dir := t.TempDir()
	commands := func(pkg string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkg), 0o600); err != nil {
			t.Fatal(err)
		}
		var have []string
		for _, g := range gates.Builtin().Defaults(gates.Node, repoFacts(dir)) {
			if len(g.Command) > 0 {
				have = append(have, g.ID+"="+strings.Join(g.Command, " "))
			}
		}
		return strings.Join(have, ",")
	}
	if got := commands(`{"scripts":{"lint":"eslint .","test":"mocha"}}`); got != "lint=npm run --silent lint,unit=npm run --silent test" {
		t.Errorf("an unknown runner's scripts: %v", got)
	}
	// A test script that runs node --test gets per-test results and coverage (M5.5 task 7).
	if got := commands(`{"scripts":{"test":"node --test"}}`); got != "unit=node --test --test-reporter=junit --test-reporter-destination={profile},coverage=node --test --experimental-test-coverage --test-reporter=lcov --test-reporter-destination={profile}" {
		t.Errorf("node --test: %v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, g := range gates.Builtin().Defaults(gates.Node, repoFacts(dir)) {
		if len(g.Command) > 0 {
			t.Errorf("an unreadable package.json has no scripts: %+v", g)
		}
	}
}

func TestGateTail(t *testing.T) {
	long := strings.Repeat("line\n", 30) + "last\n"
	if got := tail(long); len(got) != 20 || got[19] != "last" {
		t.Errorf("%d %q", len(got), got)
	}
}

func TestGateBuildFailsAndBrokenEvidence(t *testing.T) {
	h, tree := goGates(t)
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	if out, err := commit(t, h, tree, "src/broken.go", "package src\n\nfunc X() { undefined() }\n", goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, env := h.runJSON("gate", "run", "CHG-001", "T-01"); !strings.Contains(asJSON(t, env), "build fail: build exited 1") {
		t.Errorf("a build that does not compile: %v", env)
	}
	evidence := filepath.Join(h.root, ".athel", "changes", "CHG-001", "gates", "T-01.yaml")
	if err := os.WriteFile(evidence, []byte("schema: athel/gate-result@1\nchange: CHG-001\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, env := h.runJSON("gate", "run", "CHG-001", "T-01"); errCode(env) != string(aerr.StateSchema) {
		t.Errorf("an evidence file that fails its schema: %v", env)
	}
	if err := os.WriteFile(evidence, []byte("runs: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, env := h.runJSON("gate", "show", "CHG-001", "T-01"); errCode(env) != string(aerr.StateSchema) {
		t.Errorf("an unreadable evidence file: %v", env)
	}
}

func TestGateToolNotRunnable(t *testing.T) {
	h, _ := goGates(t)
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gofmt"), []byte("not a program"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.env["PATH"] = bin + string(os.PathListSeparator) + h.env["PATH"]
	if _, env := h.runJSON("gate", "run", "CHG-001", "T-01"); !strings.Contains(asJSON(t, env), "format unavailable") {
		t.Errorf("a gate tool that cannot run: %v", env)
	}
}

// complexFunc is a Go function with cyclomatic complexity 16.
const complexFunc = "package src\n\nfunc Complex(n int) int {\n\tswitch n {\n" +
	"\tcase 1:\n\tcase 2:\n\tcase 3:\n\tcase 4:\n\tcase 5:\n\tcase 6:\n\tcase 7:\n\tcase 8:\n" +
	"\tcase 9:\n\tcase 10:\n\tcase 11:\n\tcase 12:\n\tcase 13:\n\tcase 14:\n\tcase 15:\n\t}\n\treturn n\n}\n"

func TestGateFullStage(t *testing.T) {
	h, tree := goGates(t)
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	tested := map[string]string{
		"src/calc.go":      "package src\n\n// Add adds.\nfunc Add(a, b int) int {\n\treturn a + b\n}\n",
		"src/calc_test.go": "package src\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(1, 2) != 3 {\n\t\tt.Fatal(\"add\")\n\t}\n}\n",
	}
	for file, body := range tested {
		if out, err := commit(t, h, tree, file, body, goodMsg); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	h.stdin = "verdict: approved\n"
	h.mustOK("review", "save", "CHG-001", "T-01", "-")
	h.stdin = ""
	if run := h.mustOK("gate", "run", "--stage", "full", "CHG-001", "T-01"); run["green"] != true || len(run["results"].([]any)) != 14 {
		t.Fatalf("a tested, simple change is green on the full stage: %v", run)
	}
	untested := "package src\n\n// Sub subtracts.\nfunc Sub(a, b int) int {\n\tc := a - b\n\tc++\n\tc--\n\treturn c\n}\n"
	for file, body := range map[string]string{"src/sub.go": untested, "src/complex.go": complexFunc} {
		if out, err := commit(t, h, tree, file, body, goodMsg); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	_, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	msg := asJSON(t, env)
	for _, want := range []string{"coverage fail: coverage is below doc 06's bar", "complexity fail"} {
		if !strings.Contains(msg, want) {
			t.Errorf("full stage lacks %q: %s", want, msg)
		}
	}
	show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01"))
	for _, want := range []string{"changed lines", "src/complex.go: Complex has complexity 16 (limit 15)"} {
		if !strings.Contains(show, want) {
			t.Errorf("evidence lacks %q", want)
		}
	}
}

func TestGateFullStageBroken(t *testing.T) {
	h, tree := goGates(t)
	h.stdin = plannedBlast() // CRITICAL, so the mutation gate runs and must read the broken file
	h.mustOK("blast", "save", "--change", "CHG-001", "-")
	h.stdin = ""
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	if out, err := commit(t, h, tree, "src/broken.go", "package src\n\nfunc Broken( {\n", goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	_, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	msg := asJSON(t, env)
	for _, want := range []string{"coverage fail: the tests did not run to a coverage profile", "complexity fail: src/broken.go does not parse", "mutation unavailable"} {
		if !strings.Contains(msg, want) {
			t.Errorf("lacks %q: %s", want, msg)
		}
	}
	if argv, profile, done := withProfile([]string{"go", "vet"}); profile != "" || strings.Join(argv, " ") != "go vet" {
		t.Errorf("a command without the placeholder is unchanged: %v %q", argv, profile)
	} else {
		done()
	}
	if goModule(t.TempDir()) != "" {
		t.Error("no go.mod, no module")
	}
}

func TestGateACTestsAndContract(t *testing.T) {
	h, tree := goGates(t)
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	if out, err := commit(t, h, tree, "src/ac_test.go", "package src\n\nimport \"testing\"\n\nfunc TestAC1(t *testing.T) {}\n", goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	route := "package src\n\nimport \"net/http\"\n\n// Register adds a route.\nfunc Register(mux *http.ServeMux) {\n\tmux.HandleFunc(\"PUT /v1/users/{id}/phone\", nil)\n}\n"
	if out, err := commit(t, h, tree, "src/routes.go", route, goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	_, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	msg := asJSON(t, env)
	for _, want := range []string{"ac-tests fail: no changed test names AC-1", "contract fail: the diff changes contracts the plan does not name"} {
		if !strings.Contains(msg, want) {
			t.Errorf("lacks %q: %s", want, msg)
		}
	}
	if show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01")); !strings.Contains(show, "PUT /v1/users/{id}/phone") {
		t.Errorf("the unplanned route is named: %s", show)
	}
}

func TestGateOverrides(t *testing.T) {
	h, _ := goGates(t)
	cfg := filepath.Join(h.root, ".athel", "config", "gates.yaml")
	extra := "schema: athel/gates@1\nrepos:\n  users:\n    - {id: version, stage: cheap, pass: exit-zero, waivable: human, command: [go, version]}\n"
	if err := os.WriteFile(cfg, []byte(extra), 0o600); err != nil {
		t.Fatal(err)
	}
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	run := h.mustOK("gate", "run", "CHG-001", "T-01")
	if results := run["results"].([]any); len(results) != 7 || results[6].(map[string]any)["gate"] != "version" {
		t.Errorf("an added gate runs after the defaults: %v", results)
	}
	for _, bad := range []string{
		"schema: athel/gates@1\nrepos:\n  users:\n    - {id: contract, command: [go, version]}\n",
		"schema: athel/gates@1\nrepos: {users: [{id: x, pass: tests, command: [go]}]}\n",
		"repos: [",
	} {
		if err := os.WriteFile(cfg, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, env := h.runJSON("gate", "run", "CHG-001", "T-01"); errCode(env) != string(aerr.PolicyConfigInvalid) {
			t.Errorf("%q: %v", bad, env)
		}
	}
}

// TestGateLanguagesFromConfig (M5.5-plan task 3): gates.yaml's languages change how a gate is run
// for every repo of that language, and are refused when a gate could not judge the output.
func TestGateLanguagesFromConfig(t *testing.T) {
	h, _ := goGates(t)
	cfg := filepath.Join(h.root, ".athel", "config", "gates.yaml")
	lang := "schema: athel/gates@1\nlanguages:\n  - id: go\n    gates:\n      format: [{command: [go, version], format: exit}]\n"
	if err := os.WriteFile(cfg, []byte(lang), 0o600); err != nil {
		t.Fatal(err)
	}
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	// `go version` prints a line, so the format gate judges it as a formatter with files to fix.
	if _, env := h.runJSON("gate", "run", "CHG-001", "T-01"); !strings.Contains(asJSON(t, env), "format fail: the formatter wants to change files") {
		t.Errorf("the configured format command runs: %v", env)
	}
	if show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01")); !strings.Contains(show, `"command":["go","version"]`) {
		t.Errorf("its command is recorded: %s", show)
	}
	bad := "schema: athel/gates@1\nlanguages:\n  - id: go\n    gates:\n      coverage: [{command: [go, version], format: exit}]\n"
	if err := os.WriteFile(cfg, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, env := h.runJSON("gate", "run", "CHG-001", "T-01"); errCode(env) != string(aerr.PolicyConfigInvalid) || !strings.Contains(asJSON(t, env), "cannot be judged") {
		t.Errorf("a format coverage cannot read: %v", env)
	}
}

// TestUnitGateReports (M5.5-plan task 4): a runner's JUnit report and lcov tracefile are judged
// against the baseline exactly as Go's results are: a regressed and a deleted test fail the unit
// gate, uncovered changed lines fail coverage, and a report that was not written is never green.
func TestUnitGateReports(t *testing.T) {
	h, tree := goGates(t)
	bin := t.TempDir()
	node := `#!/bin/sh
dest=""
for a in "$@"; do case "$a" in --test-reporter-destination=*) dest="${a#*=}" ;; esac; done
[ -f src/noreport ] && exit 0
if [ "$1" = "--test" ]; then
  a='<testcase name="adds" classname="t" file="'"$PWD"'/test/a.test.js"/>'
  [ -f src/regress ] && a='<testcase name="adds" classname="t" file="'"$PWD"'/test/a.test.js"><failure/></testcase>'
  b='<testcase name="rounds" classname="t" file="'"$PWD"'/test/a.test.js"/>'
  [ -f src/deleted ] && b=''
  printf '<testsuites><testsuite name="math">%s%s</testsuite></testsuites>' "$a" "$b" > "$dest"
  exit 0
fi
hit=1; [ -f src/uncovered ] && hit=0
printf 'SF:%s/src/cover.go
DA:1,1
DA:2,%s
DA:3,%s
end_of_record
' "$PWD" "$hit" "$hit" > "$dest"
`
	if err := os.WriteFile(filepath.Join(bin, "node"), []byte(node), 0o700); err != nil {
		t.Fatal(err)
	}
	h.env["PATH"] = bin + string(os.PathListSeparator) + h.env["PATH"]
	cfg := "schema: athel/gates@1\nlanguages:\n  - id: go\n    gates:\n" +
		"      unit: [{command: [node, --test, --test-reporter=junit, '--test-reporter-destination={profile}'], format: junit}]\n" +
		"      coverage: [{command: [node, cov, '--test-reporter-destination={profile}'], format: lcov}]\n"
	if err := os.WriteFile(filepath.Join(h.root, ".athel", "config", "gates.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	b := h.mustOK("gate", "baseline", "CHG-001", "T-01")["baseline"].(map[string]any)
	if b["tests"].(map[string]any)["tests"].(map[string]any)["test/a.test.js math/rounds"] != "pass" || b["coverage"] != 100.0 {
		t.Fatalf("the baseline reads the reports: %v", b)
	}
	if out, err := commit(t, h, tree, "src/cover.go", "package src\n\nvar X = 1\n", goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01") // review has no round here: only unit and coverage matter
	if u, c := lastStatus(t, h, "unit"), lastStatus(t, h, "coverage"); u != "pass" || c != "pass" {
		t.Fatalf("passing reports pass: unit %s, coverage %s", u, c)
	}
	for _, tc := range []struct{ file, want string }{
		{"src/regress", "regressed: test/a.test.js math/adds"},
		{"src/deleted", "deleted: test/a.test.js math/rounds"},
		{"src/noreport", "the test report was not written"},
		{"src/uncovered", "changed lines 33.3% covered (1 of 3)"},
	} {
		if out, err := commit(t, h, tree, tc.file, "x\n", goodMsg); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		_, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
		if !strings.Contains(asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01")), tc.want) {
			t.Errorf("%s: lacks %q: %v", tc.file, tc.want, env)
		}
		if out, err := exec.Command("git", "-C", tree, "rm", "-q", tc.file).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		if out, err := exec.Command("git", "-C", tree, "-c", "user.name=A", "-c", "user.email=a@example.invalid", "commit", "-q", "-m", "test(src): drop marker", "--trailer", "Athel-Change: CHG-001", "--trailer", "Athel-Task: T-01").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
}

// TestSkippedBeforeUnavailable (M5.5-plan task 5): a gate a task does not need is skipped in any
// language, even one with no tool for it; and with no SAST tool the secret scan still runs, so a
// secret fails the gate and its absence leaves it unavailable, never green.
func TestSkippedBeforeUnavailable(t *testing.T) {
	h, tree := goGates(t)
	// "bare" is tried before Go and has only a unit command: no mutation, performance or SAST tool.
	cfg := "schema: athel/gates@1\nlanguages:\n  - id: bare\n    detect: [go.mod]\n    gates:\n      unit: [{command: [go, test, ./...], format: exit}]\n"
	if err := os.WriteFile(filepath.Join(h.root, ".athel", "config", "gates.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	for gate, want := range map[string]string{"mutation": "skipped", "performance": "skipped", "coverage": "unavailable", "security-scan": "unavailable"} {
		if got := lastStatus(t, h, gate); got != want {
			t.Errorf("%s is %s, want %s", gate, got, want)
		}
	}
	if show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01")); !strings.Contains(show, "no SAST command for this repo; the secret scan of the added lines found nothing") {
		t.Errorf("the summary says what ran: %s", show)
	}
	// Athel's commit check already refuses a secret; the gate also reads what is not committed yet.
	if err := os.WriteFile(filepath.Join(tree, "src", "conf.go"), []byte("package src\n\nconst token = \"ghp_0123456789abcdefghijABCDEFGHIJ012345\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", tree, "add", "src/conf.go").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	if got := lastStatus(t, h, "security-scan"); got != "fail" {
		t.Errorf("a secret fails the gate with no SAST tool: %s", got)
	}
	if show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01")); !strings.Contains(show, "secret in the added lines of src/conf.go (github-token)") || strings.Contains(show, "ghp_0123") {
		t.Errorf("the secret is named by file and kind, never its value: %s", show)
	}
}

// TestInstallStep (M5.5-plan task 6): the worktree gets the locked dependencies before the
// baseline, again only when the lockfile changes; a failed or refused install stops the gates with
// the reason; every install is audited, and git never sees the installed files.
func TestInstallStep(t *testing.T) {
	f := newInstallFixture(t)
	f.lang("npm, ci, --ignore-scripts")
	f.lock("v1\n")
	f.h.mustOK("gate", "baseline", "CHG-001", "T-01")
	if f.calls() != 1 {
		t.Fatalf("installed before the baseline: %d", f.calls())
	}
	if out, err := exec.Command("git", "-C", f.tree, "status", "--porcelain").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "" {
		t.Errorf("git does not see the dependencies or the marker: %q %v", out, err)
	}
	f.h.runJSON("gate", "run", "CHG-001", "T-01")
	if f.calls() != 1 {
		t.Errorf("same lockfile, no new install: %d", f.calls())
	}
	f.lock("v2\n")
	f.h.runJSON("gate", "run", "CHG-001", "T-01")
	if f.calls() != 2 {
		t.Errorf("a changed lockfile installs again: %d", f.calls())
	}
	f.lock("broken\n")
	if _, env := f.h.runJSON("gate", "run", "CHG-001", "T-01"); errCode(env) != string(aerr.ToolInstall) || !strings.Contains(asJSON(t, env), "npm ci --ignore-scripts failed (exit 1): E404 not found") {
		t.Errorf("a failed install stops the gates: %v", env)
	}
	f.lang("curl, https://example.invalid/x.sh")
	if _, env := f.h.runJSON("gate", "run", "CHG-001", "T-01"); errCode(env) != string(aerr.ToolInstall) || !strings.Contains(asJSON(t, env), "policy does not let it install") {
		t.Errorf("only a package manager may reach the network: %v", env)
	}
	if trail := f.auditTrail(); strings.Count(trail, `"tool":"install"`) != 3 || !strings.Contains(trail, `"action":"npm ci --ignore-scripts"`) || !strings.Contains(trail, `"kind":"tool_failed"`) {
		t.Errorf("each install step is audited (two that worked, one that failed): %d", strings.Count(trail, `"tool":"install"`))
	}
}

// installFixture is a Go repo seen as a "lockbox" language whose install step runs a fake npm
// that counts its calls in node_modules and fails when the lockfile says broken.
type installFixture struct {
	t    *testing.T
	h    *harness
	tree string
}

func newInstallFixture(t *testing.T) installFixture {
	h, tree := goGates(t)
	bin := t.TempDir()
	npm := "#!/bin/sh\nmkdir -p node_modules/.bin && echo \"$*\" >> node_modules/.calls\nif grep -q broken deps.lock; then echo 'E404 not found' >&2; exit 1; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(npm), 0o700); err != nil {
		t.Fatal(err)
	}
	h.env["PATH"] = bin + string(os.PathListSeparator) + h.env["PATH"]
	return installFixture{t: t, h: h, tree: tree}
}

func (f installFixture) lang(step string) {
	body := "schema: athel/gates@1\nlanguages:\n  - id: lockbox\n    detect: [go.mod]\n    gates:\n      unit: [{command: [go, test, ./...], format: exit}]\n" +
		"    install: [{when: {file: deps.lock}, steps: [[" + step + "]]}]\n"
	if err := os.WriteFile(filepath.Join(f.h.root, ".athel", "config", "gates.yaml"), []byte(body), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f installFixture) lock(body string) {
	f.t.Helper()
	if out, err := commit(f.t, f.h, f.tree, "deps.lock", body, goodMsg); err != nil {
		f.t.Fatalf("%v %s", err, out)
	}
}

func (f installFixture) calls() int {
	b, _ := os.ReadFile(filepath.Join(f.tree, "node_modules", ".calls"))
	return strings.Count(string(b), "ci --ignore-scripts")
}

func (f installFixture) auditTrail() string {
	logs, _ := filepath.Glob(filepath.Join(f.h.root, ".athel", "audit", "*"))
	var trail string
	for _, l := range logs {
		b, _ := os.ReadFile(l)
		trail += string(b)
	}
	return trail
}

// TestESLintFindings (M5.5-plan task 7): lint and complexity from ESLint's JSON, run from the
// worktree's node_modules/.bin, are judged against the baseline like any linter's lines.
func TestESLintFindings(t *testing.T) {
	h, tree := goGates(t)
	eslint := `#!/bin/sh
cx=''
case "$*" in *complexity*) cx=',{"ruleId":"complexity","line":1,"column":1,"message":"old complex"}'; [ -f src/complex ] && cx="$cx"',{"ruleId":"max-lines-per-function","line":9,"column":1,"message":"Function f has too many lines (95)."}' ;; esac
lint=''; [ -f src/lint ] && lint=',{"ruleId":"no-console","line":3,"column":1,"message":"Unexpected console statement."}'
printf '[{"filePath":"%s/main.go","messages":[{"ruleId":"semi","line":1,"column":1,"message":"old"}%s%s]}]' "$PWD" "$cx" "$lint"
exit 1
`
	if err := os.MkdirAll(filepath.Join(tree, "node_modules", ".bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "node_modules", ".bin", "eslint"), []byte(eslint), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := "schema: athel/gates@1\nlanguages:\n  - id: eslinted\n    detect: [go.mod]\n    gates:\n" +
		"      lint: [{command: [node_modules/.bin/eslint, --format, json, .], format: eslint-json}]\n" +
		"      complexity: [{command: [node_modules/.bin/eslint, --format, json, --rule, 'complexity: [error, 15]', .], format: eslint-json}]\n"
	if err := os.WriteFile(filepath.Join(h.root, ".athel", "config", "gates.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	if l, c := lastStatus(t, h, "lint"), lastStatus(t, h, "complexity"); l != "pass" || c != "pass" {
		t.Fatalf("old findings do not count: lint %s, complexity %s", l, c)
	}
	for _, marker := range []string{"src/lint", "src/complex"} {
		if out, err := commit(t, h, tree, marker, "x\n", goodMsg); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01"))
	for _, want := range []string{"main.go:3:1: no-console Unexpected console statement.", "main.go:9:1: max-lines-per-function Function f has too many lines (95)."} {
		if !strings.Contains(show, want) {
			t.Errorf("lacks the new finding %q", want)
		}
	}
	if d := fmt.Sprint(lastResult(t, h, "complexity")["details"]); strings.Contains(d, "old complex") {
		t.Errorf("a finding already on base is not reported as new: %s", d)
	}
	if l, c := lastStatus(t, h, "lint"), lastStatus(t, h, "complexity"); l != "fail" || c != "fail" {
		t.Errorf("new findings fail: lint %s, complexity %s", l, c)
	}
}

// TestNodeSecurity (M5.5-plan task 8): eslint-plugin-security's findings and npm audit's
// advisories are judged against the baseline: only new ones fail, each named with its package
// and fix, and other ESLint rules are not the security gate's.
func TestNodeSecurity(t *testing.T) {
	h, tree := goGates(t)
	eslint := `#!/bin/sh
new=''; [ -f src/evil ] && new=',{"ruleId":"security/detect-child-process","line":7,"column":1,"message":"Found require(child_process)."}'
printf '[{"filePath":"%s/main.go","messages":[{"ruleId":"security/detect-unsafe-regex","line":2,"column":1,"message":"Unsafe Regular Expression"},{"ruleId":"no-console","line":3,"column":1,"message":"console"}%s]}]' "$PWD" "$new"
exit 1
`
	npm := `#!/bin/sh
[ "$1" = audit ] || exit 2
lodash=''; grep -q lodash-old package-lock.json && lodash=',"lodash":{"name":"lodash","range":"<4.17.21","via":[{"source":1,"url":"https://github.com/advisories/GHSA-35jh-r3h4-6jhm"}],"fixAvailable":{"name":"lodash","version":"4.17.21"}}'
printf '{"vulnerabilities":{"minimist":{"name":"minimist","range":"<=0.2.3","via":[{"source":2,"url":"https://github.com/advisories/GHSA-xvch-5gv4-984h"}],"fixAvailable":true}%s}}' "$lodash"
exit 1
`
	bin := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tree, "node_modules", ".bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{filepath.Join(tree, "node_modules", ".bin", "eslint"): eslint, filepath.Join(bin, "npm"): npm} {
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	h.env["PATH"] = bin + string(os.PathListSeparator) + h.env["PATH"]
	cfg := "schema: athel/gates@1\nlanguages:\n  - id: jsec\n    detect: [go.mod]\n    gates:\n" +
		"      security-scan: [{command: [node_modules/.bin/eslint, --format, json, .], format: eslint-json}]\n" +
		"    audit: [{command: [npm, audit, --json], format: npm-audit}]\n"
	if err := os.WriteFile(filepath.Join(h.root, ".athel", "config", "gates.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := commit(t, h, tree, "package-lock.json", "{}\n", goodMsg, "--no-verify"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	for _, f := range []struct{ name, body string }{{"package-lock.json", "{\"lodash-old\": 1}\n"}, {"src/evil", "x\n"}} {
		if out, err := commit(t, h, tree, f.name, f.body, goodMsg, "--no-verify"); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	res := lastResult(t, h, "security-scan")
	got := fmt.Sprint(res["summary"], res["details"])
	for _, want := range []string{
		"new SAST finding: main.go:7:1: security/detect-child-process Found require(child_process).",
		"vulnerable dependency: GHSA-35jh-r3h4-6jhm in lodash@<4.17.21, fixed in lodash@4.17.21",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q: %s", want, got)
		}
	}
	for _, not := range []string{"detect-unsafe-regex", "no-console", "vulnerable dependency: GHSA-xvch"} {
		if strings.Contains(got, not) {
			t.Errorf("%q is on base or not a security rule: %s", not, got)
		}
	}
	if res["status"] != "fail" {
		t.Errorf("new findings fail the gate: %v", res["status"])
	}
}

// TestPythonFindings (M5.5-plan tasks 10 and 11): mypy's errors, ruff's security rules and
// pip-audit's advisories are judged against the baseline: only new ones fail.
func TestPythonFindings(t *testing.T) {
	h, tree := pythonFindingsFixture(t)
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	if ty, sec := lastStatus(t, h, "types"), lastStatus(t, h, "security-scan"); ty != "pass" || sec != "pass" {
		t.Fatalf("old errors and findings do not count: types %s, security %s", ty, sec)
	}
	for _, f := range []struct{ name, body string }{{"src/typo", "x\n"}, {"src/shell", "x\n"}, {"requirements.txt", "jinja2==2.11.2\nbadpkg==1.0\n"}} {
		if out, err := commit(t, h, tree, f.name, f.body, goodMsg, "--no-verify"); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	for _, tc := range []struct{ gate, want, not string }{
		{"types", "Incompatible return value type", "old type error"},
		{"security-scan", "new SAST finding: src/a.py:9:5: S602 subprocess call", "S101"},
		{"security-scan", "vulnerable dependency: GHSA-1111-2222-3333 in badpkg@1.0, fixed in badpkg@1.1", "PYSEC-2021-66"},
	} {
		res := lastResult(t, h, tc.gate)
		if d := fmt.Sprint(res["details"]); res["status"] != "fail" || !strings.Contains(d, tc.want) || strings.Contains(d, tc.not) {
			t.Errorf("%s: %v; want %q and not %q in %s", tc.gate, res["status"], tc.want, tc.not, d)
		}
	}
}

// pythonFindingsFixture is a Go repo seen as a Python-like language whose mypy, ruff and pip-audit
// (scripted in .venv/bin) each report one finding on base and a new one after a change.
func pythonFindingsFixture(t *testing.T) (*harness, string) {
	h, tree := goGates(t)
	scripts := map[string]string{
		"mypy": "#!/bin/sh\necho 'main.go:1: error: old type error  [misc]'\n[ -f src/typo ] && echo 'src/a.py:4: error: Incompatible return value type  [return-value]'\nexit 1\n",
		"ruff": "#!/bin/sh\necho 'main.go:2:1: S101 Use of assert detected'\n[ -f src/shell ] && echo 'src/a.py:9:5: S602 subprocess call with shell=True identified'\nexit 1\n",
		"pip-audit": "#!/bin/sh\nnew=''\ngrep -q badpkg requirements.txt && new=',{\"name\":\"badpkg\",\"version\":\"1.0\",\"vulns\":[{\"id\":\"GHSA-1111-2222-3333\",\"fix_versions\":[\"1.1\"]}]}'\n" +
			"printf '{\"dependencies\":[{\"name\":\"jinja2\",\"version\":\"2.11.2\",\"vulns\":[{\"id\":\"PYSEC-2021-66\",\"fix_versions\":[\"2.11.3\"]}]}%s]}' \"$new\"\nexit 1\n",
	}
	if err := os.MkdirAll(filepath.Join(tree, ".venv", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(tree, ".venv", "bin", name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := "schema: athel/gates@1\nlanguages:\n  - id: pyish\n    detect: [go.mod]\n    gates:\n" +
		"      types: [{command: [.venv/bin/mypy, .], format: lint-lines}]\n" +
		"      security-scan: [{command: [.venv/bin/ruff, check, --select, S, .], format: lint-lines}]\n" +
		"    audit: [{command: [.venv/bin/pip-audit, --format, json], format: pip-audit}]\n"
	if err := os.WriteFile(filepath.Join(h.root, ".athel", "config", "gates.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := commit(t, h, tree, "requirements.txt", "jinja2==2.11.2\n", goodMsg, "--no-verify"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return h, tree
}

// lastStatus is a gate's status in the task's latest gate run.
func lastStatus(t *testing.T, h *harness, gate string) string {
	t.Helper()
	s, _ := lastResult(t, h, gate)["status"].(string)
	return s
}

func TestRepoFacts(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", ".bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"package.json": `{"scripts":{"test":"jest"},"dependencies":{"express":"4"},"devDependencies":{"jest":"29"}}`, "node_modules/.bin/jest": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := repoFacts(dir)
	if !r.Scripts["test"] || !r.Deps["express"] || !r.Deps["jest"] || r.Deps["test"] || !r.Bins["jest"] {
		t.Errorf("%+v", r)
	}
	if r := repoFacts(t.TempDir()); len(r.Scripts)+len(r.Deps)+len(r.Bins) != 0 {
		t.Errorf("an empty folder: %+v", r)
	}
}

// TestGateContractNeedsAReadablePlan: a planned report that cannot be read makes the contract
// gate unavailable, never green.
func TestGateContractNeedsAReadablePlan(t *testing.T) {
	h, _ := goGates(t)
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	if err := os.WriteFile(filepath.Join(h.root, ".athel", "changes", "CHG-001", "blast-radius.md"), []byte("no report block"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	for _, want := range []string{"contract unavailable", "mutation unavailable"} {
		if !strings.Contains(asJSON(t, env), want) {
			t.Errorf("lacks %q: %v", want, env)
		}
	}
}

// TestGateMutation: a CRITICAL change's changed lines are mutated; a mutant the tests miss
// (a > that could be >=, with no test at the boundary) is named, and the score is judged.
func TestGateMutation(t *testing.T) {
	h, tree := goGates(t)
	h.stdin = plannedBlast()
	h.mustOK("blast", "save", "--change", "CHG-001", "-")
	h.reviewRound(t, "verdict: approved\n")
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	pinned := map[string]string{
		"src/pos.go":      "package src\n\n// Pos reports a positive number.\nfunc Pos(a int) bool {\n\treturn a > 0\n}\n",
		"src/pos_test.go": "package src\n\nimport \"testing\"\n\nfunc TestPos(t *testing.T) {\n\tif Pos(0) || !Pos(1) {\n\t\tt.Fatal(\"pos\")\n\t}\n}\n",
	}
	for file, body := range pinned {
		if out, err := commit(t, h, tree, file, body, goodMsg); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	run := h.mustOK("gate", "run", "--stage", "full", "CHG-001", "T-01")
	if !strings.Contains(asJSON(t, run), `"gate":"mutation","output":null,"status":"pass"`) {
		t.Fatalf("a boundary test kills the mutant: %v", run)
	}
	loose := map[string]string{
		"src/big.go":      "package src\n\n// Big reports a number over 10.\nfunc Big(a int) bool {\n\treturn a > 10\n}\n",
		"src/big_test.go": "package src\n\nimport \"testing\"\n\nfunc TestBig(t *testing.T) {\n\tif Big(0) || !Big(20) {\n\t\tt.Fatal(\"big\")\n\t}\n}\n",
	}
	for file, body := range loose {
		if out, err := commit(t, h, tree, file, body, goodMsg); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	_, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	if !strings.Contains(asJSON(t, env), "mutation fail: mutation score 50% (1 of 2 killed)") {
		t.Errorf("an untested boundary: %v", env)
	}
	if show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01")); !strings.Contains(show, "survived: src/big.go line 5: \\u003e to \\u003e=") {
		t.Errorf("the surviving mutant is named: %s", show)
	}
}

// TestGateMutantThatHangs: a mutant that makes a loop endless is stopped at its time limit and
// counts as killed, so the gate ends (here i-1 to i+1 hangs, and > to >= survives).
func TestGateMutantThatHangs(t *testing.T) {
	h, tree := goGates(t)
	h.mutantTimeout = 2 * time.Second
	h.stdin = plannedBlast()
	h.mustOK("blast", "save", "--change", "CHG-001", "-")
	h.reviewRound(t, "verdict: approved\n")
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	files := map[string]string{
		"src/sum.go":      "package src\n\n// Sum adds 1 to n.\nfunc Sum(n int) int {\n\ts := 0\n\tfor i := n; i > 0; i = i - 1 {\n\t\ts = s + i\n\t}\n\treturn s\n}\n",
		"src/sum_test.go": "package src\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {\n\tif Sum(3) != 6 {\n\t\tt.Fatal(\"sum\")\n\t}\n}\n",
	}
	for file, body := range files {
		if out, err := commit(t, h, tree, file, body, goodMsg); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	_, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	if !strings.Contains(asJSON(t, env), "mutation fail: mutation score 67% (2 of 3 killed)") {
		t.Errorf("the hanging mutant is killed, the gate ends: %v", env)
	}
}

// TestGateSecurityScan (doc 06): a new gosec finding, a secret that slipped past the hooks and a
// vulnerable dependency each fail the scan; findings already on base do not.
func TestGateSecurityScan(t *testing.T) {
	h, tree := goGates(t)
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	changes := []struct{ file, body string }{
		{"src/unsafe.go", "package src\n\nimport \"math/rand\"\n\n// N is random.\nfunc N() int { return rand.Int() }\n"},
		{"src/key.go", "package src\n\n// Token is a secret.\nconst Token = \"ghp_0123456789abcdefghijABCDEFGHIJ012345\"\n"},
		{"go.sum", "example.com/evil v1.0.0 h1:abc=\n"},
	}
	for _, c := range changes {
		if out, err := commit(t, h, tree, c.file, c.body, goodMsg, "--no-verify"); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	_, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	if !strings.Contains(asJSON(t, env), "security-scan fail: security findings the security owner must see") {
		t.Fatalf("%v", env)
	}
	show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01"))
	for _, want := range []string{"new SAST finding: src/unsafe.go:5:2: G404", "secret in the added lines of src/key.go (github-token)", "vulnerable dependency: GO-2026-0001 in example.com/evil@v1.0.0, fixed in example.com/evil@v1.0.1"} {
		if !strings.Contains(show, want) {
			t.Errorf("evidence lacks %q", want)
		}
	}
	if strings.Contains(show, "new SAST finding: main.go") || strings.Contains(show, "ghp_") {
		t.Errorf("a finding on base is not new, and a secret is never quoted: %s", show)
	}
	if out, err := commit(t, h, tree, "go.sum", "example.com/broken v1.0.0 h1:abc=\n", goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01"); !strings.Contains(asJSON(t, env), "security-scan unavailable: a dependency changed and the audit could not run") {
		t.Errorf("an audit that cannot run is unavailable, never green: %v", env)
	}
}

// TestGateVulnOnBase (M5 full eval 4, phone-e164): a vulnerability already on base, here one in
// the Go toolchain, is not the task's when it adds a dependency; a new one still fails, named
// with its fixed version. With no audit on base, every finding counts.
func TestGateVulnOnBase(t *testing.T) {
	tests := []struct {
		name, plan, sum, want, not string
	}{
		{"toolchain finding on base", "", "example.com/ok v1.0.0 h1:abc=\n",
			"already on base, not this change's: GO-2026-0009 in net/http@go1.27.3 (the Go toolchain), fixed in net/http@go1.27.4", "security-scan fail"},
		{"new finding beside it", "", "example.com/evil v1.0.0 h1:abc=\n",
			"vulnerable dependency: GO-2026-0001 in example.com/evil@v1.0.0, fixed in example.com/evil@v1.0.1", "vulnerable dependency: GO-2026-0009"},
		{"no audit on base", "paths: [main.go, src/a_test.go]", "example.com/ok v1.0.0 h1:abc=\n",
			"vulnerable dependency: GO-2026-0009", "already on base"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var plan []string
			if tt.plan != "" {
				plan = []string{"paths: [src/**]", tt.plan}
			}
			h, tree := goGates(t, plan...)
			if out, err := commit(t, h, tree, "toolchain.vuln", "\n", goodMsg, "--no-verify"); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			h.mustOK("gate", "baseline", "CHG-001", "T-01")
			if out, err := commit(t, h, tree, "go.sum", tt.sum, goodMsg, "--no-verify"); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
			show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01"))
			if !strings.Contains(show, tt.want) || strings.Contains(show, tt.not) {
				t.Errorf("want %q and not %q: %s", tt.want, tt.not, show)
			}
		})
	}
}

// TestGatePerformance (doc 06): a task whose risk_notes name a latency budget must add a
// benchmark, and every benchmark of its packages must be within the budget.
func TestGatePerformance(t *testing.T) {
	h, tree := goGates(t, "covers: [AC-1]", "covers: [AC-1], risk_notes: \"latency budget 50ms\"")
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	if _, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01"); !strings.Contains(asJSON(t, env), "performance fail: no changed Go package to benchmark against the budget 50ms") {
		t.Errorf("a budgeted task with no Go change yet: %v", env)
	}
	if out, err := commit(t, h, tree, "src/fast.go", "package src\n\n// Fast is quick.\nfunc Fast() int { return 1 }\n", goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01"); !strings.Contains(asJSON(t, env), "performance fail: no benchmark in ./src") {
		t.Errorf("a budgeted task without a benchmark: %v", env)
	}
	bench := "package src\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc BenchmarkFast(b *testing.B) {\n\tfor range b.N {\n\t\tFast()\n\t}\n}\n\n" +
		"func BenchmarkSlow(b *testing.B) {\n\tfor range b.N {\n\t\ttime.Sleep(80 * time.Millisecond)\n\t}\n}\n\nfunc TestFast(t *testing.T) { Fast() }\n"
	if out, err := commit(t, h, tree, "src/fast_test.go", bench, goodMsg); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	_, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	if !strings.Contains(asJSON(t, env), "performance fail: over the latency budget 50ms") {
		t.Errorf("a benchmark over the budget: %v", env)
	}
	if show := asJSON(t, h.mustOK("gate", "show", "CHG-001", "T-01")); !strings.Contains(show, "BenchmarkSlow takes") || strings.Contains(show, "BenchmarkFast takes") {
		t.Errorf("only the slow benchmark is named: %s", show)
	}
}

func TestGateSmallHelpers(t *testing.T) {
	if cmpOr("LOW", "x") != "LOW" || cmpOr("", "x") != "x" {
		t.Error("cmpOr")
	}
	if (&helpError{text: "usage"}).Error() != "usage" {
		t.Error("helpError")
	}
}

// lastResult is the named gate's result in a task's latest run.
func lastResult(t *testing.T, h *harness, gate string) map[string]any {
	t.Helper()
	runs := h.mustOK("gate", "show", "CHG-001", "T-01")["runs"].([]any)
	for _, r := range runs[len(runs)-1].(map[string]any)["results"].([]any) {
		if m := r.(map[string]any); m["gate"] == gate {
			return m
		}
	}
	t.Fatalf("no %s result", gate)
	return nil
}

// TestGateMigration runs a task's migrations up, down and up again on a throwaway PostgreSQL
// (doc 06; never waivable), after the online-safety checks.
func TestGateMigration(t *testing.T) {
	h, tree := goGates(t)
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
	if m := lastResult(t, h, "migration"); m["status"] != "skipped" {
		t.Errorf("no migration, nothing to check: %v", m)
	}
	steps := []struct {
		files  map[string]string
		status string
		detail string
	}{
		{map[string]string{"migrations/001_phones.up.sql": "CREATE TABLE phones (id text PRIMARY KEY);\n", "migrations/001_phones.down.sql": "DROP TABLE phones;\n"}, "pass", ""},
		{map[string]string{"migrations/002_idx.up.sql": "CREATE INDEX phones_id ON phones (id);\n", "migrations/002_idx.down.sql": "DROP INDEX phones_id;\n"}, "fail", "without CONCURRENTLY"},
		{map[string]string{"migrations/002_idx.up.sql": "SELECT 1;\n", "migrations/003_nodown.up.sql": "SELECT 1;\n"}, "fail", "003_nodown.up.sql has no down migration"},
		{map[string]string{"migrations/003_nodown.down.sql": "SELECT 1;\n", "migrations/004_broken.up.sql": "CREATE TABLE (;\n", "migrations/004_broken.down.sql": "SELECT 1;\n"}, "fail", "004_broken.up.sql"},
	}
	for i, st := range steps {
		for file, body := range st.files {
			if out, err := commit(t, h, tree, file, body, goodMsg); err != nil {
				t.Fatalf("%v %s", err, out)
			}
		}
		h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01")
		m := lastResult(t, h, "migration")
		if m["status"] != st.status || !strings.Contains(asJSON(t, m["details"]), st.detail) {
			t.Errorf("step %d: %v", i+1, m)
		}
	}
}

// pgStub is a folder with scripted initdb, pg_ctl and psql that exit with the given codes.
func pgStub(t *testing.T, initdb, pgctl int) string {
	t.Helper()
	dir := t.TempDir()
	for name, code := range map[string]int{"initdb": initdb, "pg_ctl": pgctl, "psql": 0} {
		script := "#!/bin/sh\necho " + name + " ran\nexit " + itoa(code) + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPostgresHelpers(t *testing.T) {
	stub := pgStub(t, 0, 0)
	env := map[string]string{"PATH": stub}
	r := &runCtx{env: Env{Getenv: func(k string) string { return env[k] }}}
	if got := r.findPG(); got != stub {
		t.Errorf("PATH first: %q", got)
	}
	env["PATH"], env["ATHEL_PG_BIN"] = "/nonexistent", stub
	if got := r.findPG(); got != stub {
		t.Errorf("then ATHEL_PG_BIN: %q", got)
	}
	for name, s := range map[string]string{"initdb": pgStub(t, 1, 0), "pg_ctl start": pgStub(t, 0, 1)} {
		if _, err := r.startPG(s); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s failing: %v", name, err)
		}
	}
	g := gateTask{dir: t.TempDir()}
	if why := r.runMigrations(g, pgStub(t, 1, 0), []string{"migrations/001.up.sql"}); !strings.Contains(why, "initdb") {
		t.Errorf("a database that cannot start: %q", why)
	}
	if got := r.staticMigrationChecks(g, []string{"migrations/missing.up.sql"}); len(got) != 1 || !strings.Contains(got[0], "no such file") {
		t.Errorf("an unreadable migration is reported: %q", got)
	}
	if got := strings.Join(dirsOf([]string{"b/2.sql", "a/1.sql", "b/3.sql"}), ","); got != "a,b" {
		t.Errorf("%q", got)
	}
}

// TestGatesUnavailableWithoutABaselineCommit: when the baseline's commit cannot be read (the
// evidence points at a commit the worktree does not have), every gate judged against it is
// unavailable, never green.
func TestGatesUnavailableWithoutABaselineCommit(t *testing.T) {
	h, _ := goGates(t, "covers: [AC-1]", "covers: [AC-1], risk_notes: \"latency budget 50ms\"")
	h.stdin = plannedBlast() // CRITICAL: mutation runs too
	h.mustOK("blast", "save", "--change", "CHG-001", "-")
	h.stdin = ""
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	evidence := filepath.Join(h.root, ".athel", "changes", "CHG-001", "gates", "T-01.yaml")
	b, err := os.ReadFile(evidence)
	if err != nil {
		t.Fatal(err)
	}
	head := h.mustOK("gate", "show", "CHG-001", "T-01")["baseline"].(map[string]any)["head"].(string)
	if err := os.WriteFile(evidence, []byte(strings.ReplaceAll(string(b), head, strings.Repeat("deadbeef", 5))), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, env := h.runJSON("gate", "run", "--stage", "full", "CHG-001", "T-01"); errCode(env) != string(aerr.GateRed) {
		t.Fatalf("the run is red, not stopped: %v", env)
	}
	for _, gate := range []string{"lint", "security-scan", "coverage", "complexity", "mutation", "performance", "migration"} {
		if m := lastResult(t, h, gate); m["status"] != "unavailable" {
			t.Errorf("%s: %v", gate, m)
		}
	}
}

// TestTestArtifactsDoNotHoldTheBaseline (M5 smoke run 1): a coverage or profile file a test run
// leaves in the worktree is ignored, so it cannot hold the next task's baseline, which no agent
// could otherwise clear; an uncommitted source file still does.
func TestTestArtifactsDoNotHoldTheBaseline(t *testing.T) {
	h, tree := goGates(t)
	for _, f := range []string{"cover.out", "src/coverage.out", "src.test", "cpu.prof", "pkg.coverprofile"} {
		if err := os.WriteFile(filepath.Join(tree, f), []byte("mode: set\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h.mustOK("gate", "baseline", "CHG-001", "T-01")
	other := filepath.Join(h.root, ".athel", "changes", "CHG-001", "gates", "T-01.yaml")
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "src", "half.go"), []byte("package src\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, env := h.runJSON("gate", "baseline", "CHG-001", "T-01"); code != aerr.ExitState || !strings.Contains(asJSON(t, env), "uncommitted changes") {
		t.Errorf("an uncommitted source file holds the baseline: %v", env)
	}
}

func TestExcludeTestArtifacts(t *testing.T) {
	r := &runCtx{env: Env{Getenv: os.Getenv}}
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", "--bare", repo).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	p := filepath.Join(repo, "info", "exclude")
	if err := os.WriteFile(p, []byte("# git's own\n*.log"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time changes nothing
		if err := r.excludeTestArtifacts(repo); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(p); string(b) != "# git's own\n*.log\ncover.out\ncoverage.out\n*.coverprofile\n*.test\n*.prof\n/node_modules/\n/.venv/\n/.athel-install\n" {
		t.Errorf("exclude = %q", b)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := r.excludeTestArtifacts(repo); err == nil {
		t.Error("an unreadable exclude file is an error")
	}
	if err := r.excludeTestArtifacts(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("a folder that is no repo is an error")
	}
}
