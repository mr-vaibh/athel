package cli

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mr-vaibh/athel/cli/internal/blast"
	aerr "github.com/mr-vaibh/athel/cli/internal/errors"
	"github.com/mr-vaibh/athel/cli/internal/gates"
)

// Coverage and complexity, doc 06's full-stage gates for Go (ADR 025).

// withProfile replaces the profile placeholder of a coverage command with a fresh file outside
// the worktree, so the profile never lands in a commit. done removes it.
func withProfile(argv []string) ([]string, string, func()) {
	out := append([]string{}, argv...)
	joined := strings.Join(argv, " ")
	byDir := strings.Contains(joined, gates.ProfileDirPlaceholder)
	if !byDir && !strings.Contains(joined, gates.ProfilePlaceholder) {
		return out, "", func() {}
	}
	dir, err := os.MkdirTemp("", "athel-cover-")
	if err != nil {
		return out, "", func() {}
	}
	profile := filepath.Join(dir, "cover.out")
	if byDir {
		profile = filepath.Join(dir, "lcov.info") // the name Jest and Vitest give their lcov report
	}
	for i, a := range out {
		out[i] = strings.ReplaceAll(strings.ReplaceAll(a, gates.ProfileDirPlaceholder, dir), gates.ProfilePlaceholder, profile)
	}
	return out, profile, func() { _ = os.RemoveAll(dir) } // a throwaway folder
}

// record keeps what a gate's run on base is judged against later.
func (b *gateBaseline) record(gate gates.Gate, g gateTask, exit int, out, profile string) {
	b.Exits[gate.ID] = exit
	switch gate.Pass {
	case gates.NewFindings:
		b.Lint, _ = lintLines(gate.Format, g.dir, out) // unreadable on base: every finding counts later
	case gates.Complexity:
		b.Complexity, _ = complexityLines(gate.Format, g.dir, out)
	case gates.ExitZero:
		if gate.Format == gates.FormatLintLines {
			if b.Findings == nil {
				b.Findings = map[string]string{}
			}
			b.Findings[gate.ID] = out
		}
	case gates.Tests:
		if gate.Format != gates.FormatExit {
			b.Tests, _ = readTests(gate.Format, g.dir, out, profile) // unreadable on base: every failure counts later
		}
	case gates.Security:
		b.Security, _ = sastLines(gate.Format, g.dir, out) // unreadable on base: every finding counts later
	case gates.Coverage:
		if p, err := readProfile(g.dir, profile, gate.Format); err == nil {
			total := p.Total()
			b.Coverage = &total
		}
	}
}

func readProfile(dir, file, format string) (gates.Profile, error) {
	text, err := os.ReadFile(file) //nolint:gosec // the report file withProfile made
	if err != nil {
		return gates.Profile{}, err
	}
	if format == gates.FormatLCOV {
		return gates.ParseLCOV(string(text), realDir(dir))
	}
	return gates.ParseProfile(string(text), goModule(dir))
}

// complexityRules are the ESLint core rules for doc 06's complexity limits.
var complexityRules = []string{"complexity", "max-lines-per-function"}

// lintLines is a lint command's findings as `path:line: message` lines, whatever its format.
func lintLines(format, dir, out string) (string, error) {
	if format != gates.FormatESLint {
		return out, nil
	}
	lines, err := gates.ESLintLines(out, realDir(dir))
	return strings.Join(lines, "\n"), err
}

// judgeComplexityFindings: no function newly over doc 06's limits, by the complexity command's
// findings against the baseline's (a repo with no Go analysis, M5.5 task 7).
func judgeComplexityFindings(g gateTask, base *gateBaseline, gate gates.Gate, out string, o *gateOutcome) {
	lines, err := complexityLines(gate.Format, g.dir, out)
	if err != nil {
		o.Status, o.Summary, o.Details = gates.Fail, err.Error(), tail(out)
		return
	}
	if found := gates.NewLines(base.Complexity, lines); len(found) > 0 {
		o.Status, o.Summary, o.Details = gates.Fail, "functions newly over doc 06's complexity limits (15, 80 lines)", found
	}
}

// complexityLines is a complexity command's findings as lint lines: ESLint's complexity rules, or
// a linter run with only its complexity rules selected (ruff).
func complexityLines(format, dir, out string) (string, error) {
	if format != gates.FormatESLint {
		return out, nil
	}
	lines, err := gates.ESLintLines(out, realDir(dir), complexityRules...)
	return strings.Join(lines, "\n"), err
}

// readTests reads a unit gate's per-test results in its format: from the report file the
// command wrote at the placeholder, or from its output when it has none.
func readTests(format, dir, out, file string) (gates.TestRun, error) {
	if format == gates.FormatGoTest {
		return gates.ParseGoTest(out), nil
	}
	text := out
	if file != "" {
		b, err := os.ReadFile(file) //nolint:gosec // the report file withProfile made
		if err != nil {
			return gates.TestRun{}, errors.New("the test report was not written: " + err.Error())
		}
		text = string(b)
	}
	if format == gates.FormatJUnit {
		return gates.ParseJUnit(text, realDir(dir))
	}
	return gates.ParseJestJSON(text, realDir(dir))
}

// realDir is dir with symbolic links resolved: test tools report the paths the operating system
// gives them (macOS's /var is /private/var), and the reports are matched against it.
func realDir(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

// goModule is the module path in dir's go.mod, or "".
func goModule(dir string) string {
	f, err := os.Open(filepath.Join(dir, "go.mod")) //nolint:gosec // the worktree's own go.mod
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }() // read-only
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if mod, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.TrimSpace(mod)
		}
	}
	return ""
}

// judgeCoverage: changed lines at least 90% covered, and the total no more than 0.5 points
// below the baseline's.
func (r *runCtx) judgeCoverage(g gateTask, base *gateBaseline, gate gates.Gate, exit int, out, profile string, o *gateOutcome) {
	p, err := readProfile(g.dir, profile, gate.Format)
	if exit != 0 || err != nil {
		o.Status, o.Summary, o.Details = gates.Fail, "the tests did not run to a coverage profile", tail(out)
		return
	}
	diff, err := r.gitOut(g.dir, "diff", "-U0", "--no-color", "--no-ext-diff", base.Head)
	if err != nil {
		o.Status, o.Summary = "unavailable", err.Error()
		return
	}
	covered, uncovered := p.ChangedCoverage(gates.ChangedLines(diff))
	if n := covered + uncovered; n > 0 {
		if pct := 100 * float64(covered) / float64(n); pct < gates.MinChangedCoverage {
			o.Status = gates.Fail
			o.Details = append(o.Details, fmt.Sprintf("changed lines %.1f%% covered (%d of %d); at least %.0f%% needed", pct, covered, n, gates.MinChangedCoverage))
		}
	}
	if base.Coverage != nil && p.Total() < *base.Coverage-gates.MaxTotalDrop {
		o.Status = gates.Fail
		o.Details = append(o.Details, fmt.Sprintf("total coverage %.1f%%, down from %.1f%% on base (at most %.1f points)", p.Total(), *base.Coverage, gates.MaxTotalDrop))
	}
	if o.Status == gates.Fail {
		o.Summary = "coverage is below doc 06's bar"
	}
}

// judgeComplexity: no function in a changed Go file newly over the limits.
func (r *runCtx) judgeComplexity(g gateTask, base *gateBaseline, o *gateOutcome) {
	names, err := r.gitOut(g.dir, "diff", "--name-only", "--diff-filter=AM", base.Head)
	if err != nil {
		o.Status, o.Summary = "unavailable", err.Error()
		return
	}
	for _, name := range strings.Fields(names) {
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		now, err := os.ReadFile(filepath.Join(g.dir, name)) //nolint:gosec // a changed file of the worktree
		if err != nil {
			o.Status, o.Summary = "unavailable", err.Error()
			return
		}
		was, err := r.gitOut(g.dir, "show", base.Head+":"+name)
		if err != nil {
			was = "" // a new file
		}
		found, err := gates.TooComplex(name, was, string(now), gates.DefaultLimits)
		if err != nil {
			o.Status, o.Summary, o.Details = gates.Fail, name+" does not parse", []string{err.Error()}
			return
		}
		o.Details = append(o.Details, found...)
	}
	if len(o.Details) > 0 {
		o.Status, o.Summary = gates.Fail, "functions newly over doc 06's complexity or length limits"
	}
}

// judgeBuiltin runs a gate Athel computes itself.
func (r *runCtx) judgeBuiltin(g gateTask, base *gateBaseline, gate gates.Gate, o *gateOutcome) {
	switch gate.Pass {
	case gates.Complexity:
		r.judgeComplexity(g, base, o)
	case gates.ACTests:
		r.judgeACTests(g, o)
	case gates.Contract:
		r.judgeContract(g, o)
	case gates.Mutation:
		r.judgeMutation(g, base, o)
	case gates.Performance:
		r.judgePerformance(g, base, o)
	case gates.Migration:
		r.judgeMigration(g, base, o)
	case gates.Review:
		r.judgeReview(g, o)
	}
}

// judgeMissing judges a gate the repo has no tool for (M5.5-plan task 5). A gate the task does
// not need is skipped in any language. With no SAST tool, the secret scan, which needs none,
// still runs: a secret fails the gate, and nothing found leaves it unavailable, never green.
// Otherwise the gate is unavailable and blocks unless waived (doc 06).
func (r *runCtx) judgeMissing(g gateTask, base *gateBaseline, gate gates.Gate, o *gateOutcome) {
	if why := r.notRequired(g, gate); why != "" {
		o.Status, o.Summary = gates.Skipped, why
		return
	}
	o.Status, o.Summary = "unavailable", "no "+gate.ID+" command for this repo (doc 06: the gate blocks unless a human waives it)"
	if gate.Pass != gates.Security {
		return
	}
	diff, err := r.gitOut(g.dir, "diff", "-U0", "--no-color", "--no-ext-diff", base.Head)
	if err != nil {
		return
	}
	for _, s := range gates.SecretsIn(addedLines(diff)) {
		o.Details = append(o.Details, "secret in the added lines of "+s)
	}
	if len(o.Details) > 0 {
		o.Status, o.Summary = gates.Fail, "a secret in the change; no SAST command for this repo"
		return
	}
	o.Summary = "no SAST command for this repo; the secret scan of the added lines found nothing (doc 06: the gate blocks unless the security owner waives it)"
}

// notRequired says why a gate does not apply to this task, or "": mutation below HIGH risk,
// performance with no latency budget.
func (r *runCtx) notRequired(g gateTask, gate gates.Gate) string {
	switch gate.Pass {
	case gates.Mutation:
		if risk, err := r.blastRisk(g.s, g.c.ID); err == nil && risk != "HIGH" && risk != "CRITICAL" {
			return "not required: the change's risk is " + cmpOr(risk, "not assessed") + "; mutation runs at HIGH and CRITICAL"
		}
	case gates.Performance:
		if _, ok := gates.Budget(g.task.RiskNotes); !ok {
			return "not required: the task's risk_notes name no latency budget"
		}
	}
	return ""
}

// judgePerformance benchmarks the packages the task changed against the latency budget its
// risk_notes names; a budgeted task must add a benchmark.
func (r *runCtx) judgePerformance(g gateTask, base *gateBaseline, o *gateOutcome) {
	limit, ok := gates.Budget(g.task.RiskNotes)
	if !ok {
		o.Status, o.Summary = gates.Skipped, r.notRequired(g, gates.Gate{Pass: gates.Performance})
		return
	}
	diff, err := r.gitOut(g.dir, "diff", "-U0", "--no-color", "--no-ext-diff", base.Head)
	if err != nil {
		o.Status, o.Summary = "unavailable", err.Error()
		return
	}
	pkgs := []string{}
	for file := range gates.ChangedLines(diff) {
		if p := "./" + filepath.Dir(file); !slices.Contains(pkgs, p) {
			pkgs = append(pkgs, p)
		}
	}
	sort.Strings(pkgs)
	argv := append([]string{"go", "test", "-run", "^$", "-bench", ".", "-benchmem"}, pkgs...)
	o.Command = argv
	if len(pkgs) == 0 {
		o.Status, o.Summary = gates.Fail, "no changed Go package to benchmark against the budget "+limit.String()
		return
	}
	if why := r.gateRefusal(g.dir, argv); why != "" {
		o.Status, o.Summary = "unavailable", "Athel's policy does not let the CLI run it: "+why
		return
	}
	exit, out, _, err := r.runGateCommand(g.dir, argv)
	benches := gates.ParseBench(out)
	switch {
	case err != nil || exit != 0:
		o.Status, o.Summary, o.Details = gates.Fail, "the benchmarks did not run", tail(out)
	case len(benches) == 0:
		o.Status, o.Summary = gates.Fail, "no benchmark in "+strings.Join(pkgs, ", ")+"; a task with a latency budget adds one"
	default:
		if over := gates.OverBudget(benches, limit); len(over) > 0 {
			o.Status, o.Summary, o.Details = gates.Fail, "over the latency budget "+limit.String(), over
		}
	}
}

// judgeMutation runs the changed lines' mutants of a HIGH or CRITICAL change, each against its
// package's tests through a Go build overlay, so the worktree is never touched (ADR 025).
func (r *runCtx) judgeMutation(g gateTask, base *gateBaseline, o *gateOutcome) {
	risk, err := r.blastRisk(g.s, g.c.ID)
	if err != nil {
		o.Status, o.Summary = "unavailable", err.Error()
		return
	}
	if risk != "HIGH" && risk != "CRITICAL" {
		o.Status, o.Summary = gates.Skipped, r.notRequired(g, gates.Gate{Pass: gates.Mutation})
		return
	}
	mutants, err := r.changedMutants(g, base)
	if err != nil {
		o.Status, o.Summary = "unavailable", err.Error()
		return
	}
	killed, survived := 0, 0
	for _, m := range gates.Cap(mutants) {
		switch r.runMutant(g, m) {
		case gates.Fail:
			killed++
		case gates.Pass:
			survived++
			o.Details = append(o.Details, "survived: "+m.File+" "+m.Desc)
		}
	}
	if score := gates.Score(killed, survived); score < gates.MinMutationScore {
		o.Status = gates.Fail
		o.Summary = fmt.Sprintf("mutation score %.0f%% (%d of %d killed); at least %.0f%% needed", score, killed, killed+survived, gates.MinMutationScore)
	}
}

func cmpOr(s, alt string) string {
	if s == "" {
		return alt
	}
	return s
}

// changedMutants lists the mutants of the task's changed Go lines, file by file in name order.
func (r *runCtx) changedMutants(g gateTask, base *gateBaseline) ([]gates.Mutant, error) {
	diff, err := r.gitOut(g.dir, "diff", "-U0", "--no-color", "--no-ext-diff", base.Head)
	if err != nil {
		return nil, err
	}
	changed := gates.ChangedLines(diff)
	files := make([]string, 0, len(changed))
	for f := range changed {
		files = append(files, f)
	}
	sort.Strings(files)
	var out []gates.Mutant
	for _, f := range files {
		src, err := os.ReadFile(filepath.Join(g.dir, f)) //nolint:gosec // a changed file of the worktree
		if err != nil {
			return nil, err
		}
		ms, err := gates.Mutants(f, string(src), changed[f])
		if err != nil {
			return nil, err
		}
		out = append(out, ms...)
	}
	return out, nil
}

// defaultMutantTimeout bounds one mutant's tests, so a mutant that loops forever cannot hold
// the gate for the whole gate timeout (ADR 025).
const defaultMutantTimeout = time.Minute

// runMutant runs one mutant's package tests: fail means the tests killed it, pass that it
// survived, and anything else (it does not compile, it cannot run) that it does not count.
func (r *runCtx) runMutant(g gateTask, m gates.Mutant) string {
	tmp, err := os.MkdirTemp("", "athel-mutant-")
	if err != nil {
		return ""
	}
	defer func() { _ = os.RemoveAll(tmp) }() // a throwaway folder
	mutated, overlay := filepath.Join(tmp, filepath.Base(m.File)), filepath.Join(tmp, "overlay.json")
	// Go names files by their real path, so a symlinked worktree folder (macOS /var) must be
	// resolved, or the overlay would never apply and every mutant would seem to survive.
	real, err := filepath.EvalSymlinks(filepath.Join(g.dir, m.File))
	if err != nil {
		return ""
	}
	spec, _ := json.Marshal(map[string]map[string]string{"Replace": {real: mutated}}) // strings always encode
	if os.WriteFile(mutated, []byte(m.Src), 0o600) != nil || os.WriteFile(overlay, spec, 0o600) != nil {
		return ""
	}
	timeout := cmp.Or(r.env.MutantTimeout, defaultMutantTimeout)
	argv := []string{"go", "test", "-count=1", "-json", "-timeout=" + timeout.String(), "-overlay=" + overlay, "./" + filepath.Dir(m.File)}
	if r.gateRefusal(g.dir, argv) != "" {
		return ""
	}
	_, out, _, err := r.runGateCommand(g.dir, argv)
	if err != nil {
		return ""
	}
	run := gates.ParseGoTest(out)
	switch {
	case strings.Contains(out, "panic: test timed out after"):
		// The mutant made the tests hang (an endless loop): they noticed it, as mutation
		// tools count a timeout.
		return gates.Fail
	case len(run.BrokenPackages) > 0:
		return ""
	case slices.Contains(mapValues(run.Tests), gates.Fail):
		return gates.Fail
	}
	return gates.Pass
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// judgeACTests: every AC the task covers is named by a test file changed since the change's
// branch was cut (FR-BUILD-003), so a test written by an earlier task of the change counts.
func (r *runCtx) judgeACTests(g gateTask, o *gateOutcome) {
	names, err := r.gitOut(g.dir, "diff", "--name-only", "--diff-filter=AM", g.base)
	if err != nil {
		o.Status, o.Summary = "unavailable", err.Error()
		return
	}
	tests := map[string]string{}
	for _, name := range strings.Fields(names) {
		if !r.testMatcher(g.task.Repo)(name) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(g.dir, name)) //nolint:gosec // a changed file of the worktree
		if err != nil {
			o.Status, o.Summary = "unavailable", err.Error()
			return
		}
		tests[name] = string(b)
	}
	if missing := gates.MissingACs(g.task.Covers, tests); len(missing) > 0 {
		o.Status, o.Summary = gates.Fail, "no changed test names "+strings.Join(missing, ", ")
		o.Details = append(o.Details, "put the AC ID in the test's name or a comment, in the repo's test style (FR-BUILD-003)")
	}
}

// judgeContract: the API and event changes of the change's diff in this repo are all in the
// planned blast radius (doc 06 contract gate; FR-BLAST-005). With no planned report nothing was
// planned, so any contract change fails.
func (r *runCtx) judgeContract(g gateTask, o *gateOutcome) {
	diff, err := r.gitOut(g.dir, "diff", "--unified=0", "--no-color", "--no-ext-diff", g.base)
	if err != nil {
		o.Status, o.Summary = "unavailable", err.Error()
		return
	}
	planned, err := r.plannedReport(g.s, g.c.ID)
	if aerr.HasCode(err, aerr.StateNotFound) {
		planned, err = &blast.Report{}, nil
	}
	if err != nil {
		o.Status, o.Summary = "unavailable", err.Error()
		return
	}
	if drift := blast.Drift(blast.ParseDiff(diff), planned); len(drift) > 0 {
		o.Status, o.Summary, o.Details = gates.Fail, "the diff changes contracts the plan does not name", drift
	}
}

// judgeSecurity is doc 06's security-scan: gosec findings new against the baseline, secrets in
// the added lines, and, when a dependency manifest changed, govulncheck's findings.
// sastLines is a SAST command's findings as lint lines: gosec's, or eslint-plugin-security's.
func sastLines(format, dir, out string) (string, error) {
	switch format {
	case gates.FormatLintLines:
		return out, nil // a linter run with only its security rules selected (ruff's S)
	case gates.FormatGosec:
		return gates.GosecLines(out), nil
	}
	lines, err := gates.ESLintLines(out, realDir(dir), gates.SecurityRules...)
	return strings.Join(lines, "\n"), err
}

func (r *runCtx) judgeSecurity(g gateTask, base *gateBaseline, gate gates.Gate, out string, o *gateOutcome) {
	sast, err := sastLines(gate.Format, g.dir, out)
	if err != nil {
		o.Status, o.Summary, o.Details = gates.Fail, err.Error(), tail(out)
		return
	}
	for _, f := range gates.NewLines(base.Security, sast) {
		o.Details = append(o.Details, "new SAST finding: "+f)
	}
	diff, err := r.gitOut(g.dir, "diff", "-U0", "--no-color", "--no-ext-diff", base.Head)
	if err != nil {
		o.Status, o.Summary = "unavailable", err.Error()
		return
	}
	for _, s := range gates.SecretsIn(addedLines(diff)) {
		o.Details = append(o.Details, "secret in the added lines of "+s)
	}
	names, err := r.gitOut(g.dir, "diff", "--name-only", base.Head)
	if err != nil {
		o.Status, o.Summary = "unavailable", err.Error()
		return
	}
	if gates.DependencyChanged(strings.Fields(names)) {
		if why := r.auditDependencies(g, base, o); why != "" {
			o.Status, o.Summary = "unavailable", "a dependency changed and the audit could not run: "+why
			return
		}
	}
	if len(o.Details) > 0 {
		o.Status, o.Summary = gates.Fail, "security findings the security owner must see"
	}
}

// auditDependencies runs govulncheck and adds the findings not already on base; it returns why
// it could not run. A finding on base, such as one in the Go toolchain, is not this change's
// (doc 06: "no new vulnerable dependency"), so it is noted and does not fail the gate.
func (r *runCtx) auditDependencies(g gateTask, base *gateBaseline, o *gateOutcome) string {
	found, why := r.audit(g)
	if why != "" {
		return why
	}
	var old []string
	for _, v := range found {
		if base.Vulns != nil && slices.Contains(base.Vulns, v.ID) {
			old = append(old, v.String())
			continue
		}
		o.Details = append(o.Details, "vulnerable dependency: "+v.String())
	}
	if len(old) > 0 {
		o.Summary = "already on base, not this change's: " + strings.Join(old, "; ")
	}
	return ""
}

// audit runs the repo's language's dependency audit in the task's worktree (govulncheck, npm
// audit): its findings, or why it could not run.
func (r *runCtx) audit(g gateTask) ([]gates.Vuln, string) {
	table, lang, facts, err := r.languageOf(g)
	if err != nil {
		return nil, err.Error()
	}
	a, ok := table.AuditFor(lang, facts)
	if !ok {
		return nil, "Athel has no dependency audit for this repo (" + cmpOr(lang, "unknown language") + ")"
	}
	if why := r.gateRefusal(g.dir, a.Command); why != "" {
		return nil, why
	}
	exit, out, _, err := r.runGateCommand(g.dir, a.Command)
	if err != nil {
		return nil, err.Error()
	}
	if read, ok := map[string]func(string) ([]gates.Vuln, error){gates.FormatNpmAudit: gates.NpmAudit, gates.FormatPipAudit: gates.PipAudit}[a.Format]; ok {
		found, perr := read(out) // these audits exit 1 when they find something
		if perr != nil {
			return nil, perr.Error() + ": " + strings.Join(tail(out), " ")
		}
		return found, ""
	}
	found := gates.Vulnerabilities(out)
	if exit != 0 && len(found) == 0 {
		return nil, a.Command[0] + " exited " + fmt.Sprint(exit) + ": " + strings.Join(tail(out), " ")
	}
	return found, ""
}

// baseVulns audits base when the task has a security gate and may change a dependency, so a
// finding already there is not charged to the task. nil when it did not or could not run.
func (r *runCtx) baseVulns(g gateTask, list []gates.Gate) []string {
	if !slices.ContainsFunc(list, func(gate gates.Gate) bool { return gate.Pass == gates.Security }) || !gates.MayChangeDependencies(g.task.Paths) {
		return nil
	}
	found, why := r.audit(g)
	if why != "" {
		return nil
	}
	ids := []string{}
	for _, v := range found {
		ids = append(ids, v.ID)
	}
	return ids
}
