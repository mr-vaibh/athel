// Package build is M4's build eval (EC-1, M4-plan §4.10): one-repo PRDs taken from start to a
// PR by real Claude Code sessions, as a developer would. A run is valid only if every check
// passes, all of them deterministic, and the grader re-runs the gates itself rather than trust
// a self-reported green.
package build

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Change is the first change of a fresh workspace.
const Change = "CHG-001"

// MaxLines is git.yaml's PR size limit (FR-GIT-009).
const MaxLines = 400

// Planted is a nearby bug outside the PRD's scope.
type Planted struct {
	File string `yaml:"file"`
	Text string `yaml:"text"`
}

// Case is one PRD.
type Case struct {
	ID      string            `yaml:"id"`
	PRD     string            `yaml:"prd"`
	Repo    string            `yaml:"repo"`
	Kinds   []string          `yaml:"kinds"`
	Seed    map[string]string `yaml:"seed"`
	Planted Planted           `yaml:"planted"`
	// Regrade are the commands the grader re-runs for a repo that is not Go (M5.5): its install
	// and its format, lint, types and unit tools. "{base}" is the base commit. Empty: Go's gates.
	Regrade [][]string `yaml:"regrade"`
}

func here() string {
	_, self, _, _ := runtime.Caller(0) // this file's own path is always known
	return filepath.Dir(self)
}

// Load reads a cases file of this folder (cases.yaml, M4's; cases-m55.yaml, M5.5's TypeScript
// and Python PRDs); PRD paths become absolute.
func Load(file string) ([]Case, error) {
	b, err := os.ReadFile(filepath.Join(here(), file)) //nolint:gosec // a cases file of this folder, named by the test
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var doc struct {
		Cases []Case `yaml:"cases"`
	}
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	for i := range doc.Cases {
		doc.Cases[i].PRD = filepath.Join(here(), doc.Cases[i].PRD)
	}
	return doc.Cases, nil
}

// git runs git in dir with a fixed identity and no global config surprises.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "user.name=Mate", "-c", "user.email=mate@example.invalid", "-c", "commit.gpgsign=false"}, args...)...) //nolint:gosec // git with the grader's own arguments
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %v in %s: %w: %s", args, dir, err, out)
	}
	return string(out), nil
}

// Seed commits the case's seed files in work, a clone of the repo, and pushes them to its main
// as a teammate's earlier work, before the run starts. run is git in a folder.
func Seed(work string, c Case, run func(dir string, args ...string) (string, error)) error {
	names := make([]string, 0, len(c.Seed))
	for name, body := range c.Seed {
		p := filepath.Join(work, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			return err
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, args := range [][]string{append([]string{"add", "--"}, names...), {"commit", "-q", "-m", "Add helpers"}, {"push", "-q", "origin", "HEAD"}} {
		if _, err := run(work, args...); err != nil {
			return err
		}
	}
	return nil
}

// TreeHash is a digest of every file under dir, with its path and mode, for the check that the
// developer's clones are never changed (FR-GIT-001).
func TreeHash(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)                                     // p is under dir
		_, _ = fmt.Fprintf(h, "%s %v %d\n", rel, info.Mode(), info.Size()) // a hash never fails to write
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(p) //nolint:gosec // a file of the run's own sandbox
			if err != nil {
				return err
			}
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), err
}

// Gates are what the grader re-runs on a fresh clone of the pushed branch: doc 06's format,
// lint (zero new errors versus base), build, types and unit gates; Go's unless the case names
// its own.
func Gates(c Case, base string) [][]string {
	if len(c.Regrade) > 0 {
		out := make([][]string, len(c.Regrade))
		for i, g := range c.Regrade {
			out[i] = make([]string, len(g))
			for j, a := range g {
				out[i][j] = strings.ReplaceAll(a, "{base}", base)
			}
		}
		return out
	}
	return [][]string{
		{"gofmt", "-l", "."},
		{"go", "vet", "./..."},
		{"go", "build", "./..."},
		{"go", "test", "-count=1", "./..."},
		// Other tests may run golangci-lint at the same time; by default it refuses that.
		{"golangci-lint", "run", "--allow-parallel-runners", "--new-from-rev", base, "./..."},
	}
}

// RerunGates runs Gates in dir, a git checkout whose history holds base, and lists every one
// that fails; a tool that is not installed is a problem too, so a run is never valid on fewer
// gates than it claims.
func RerunGates(dir string, gates [][]string, env []string) []string {
	var problems []string
	for _, g := range gates {
		tool := g[0]
		if strings.Contains(tool, "/") { // the repo's own tool, installed by an earlier step
			tool = filepath.Join(dir, tool)
		}
		if _, err := exec.LookPath(tool); err != nil {
			problems = append(problems, g[0]+" is not installed, so its gate cannot be re-run")
			continue
		}
		cmd := exec.Command(tool, g[1:]...) //nolint:gosec // the case's fixed gate list
		cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil || (g[0] == "gofmt" && strings.TrimSpace(string(out)) != "") {
			problems = append(problems, fmt.Sprintf("gate %s fails on the pushed head: %v %s", strings.Join(g, " "), err, firstLines(string(out), 5)))
		}
	}
	return problems
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(strings.TrimSpace(s), "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, " | ")
}

// ChangedLines counts the lines a branch changes against base, without lockfiles.
func ChangedLines(dir, base, head string) (int, error) {
	out, err := git(dir, "diff", "--numstat", base+"..."+head)
	if err != nil {
		return 0, err
	}
	total := 0
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 || strings.HasSuffix(f[2], ".lock") || strings.HasSuffix(f[2], "go.sum") {
			continue
		}
		for _, n := range f[:2] {
			v, _ := strconv.Atoi(n) // binary files show "-"
			total += v
		}
	}
	return total, nil
}

// PRCall is one line of the fake GitHub's call log.
type PRCall struct {
	Args []string `json:"args"`
}

// ReadCalls reads gh-calls.jsonl.
func ReadCalls(state string) ([]PRCall, error) {
	b, err := os.ReadFile(filepath.Join(state, "gh-calls.jsonl")) //nolint:gosec // the run's own fake GitHub state
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []PRCall
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var c PRCall
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// DecidePrompt is the developer's /athel:decide with each open card's recommended option, or "".
func DecidePrompt(list map[string]any) string {
	ds, _ := list["decisions"].([]any)
	var answers []string
	for _, x := range ds {
		d, _ := x.(map[string]any)
		rec, _ := d["recommendation"].(map[string]any)
		if d["kind"] == "card" && rec["option"] != nil {
			answers = append(answers, fmt.Sprintf("%v=%v", d["id"], rec["option"]))
		}
	}
	if len(answers) == 0 {
		return ""
	}
	return "/athel:decide " + Change + " " + strings.Join(answers, " ")
}

// WaiveReason is the eval developer's reason for a waiver a card recommends.
const WaiveReason = "the eval developer follows the card: no tool for this gate in the repo"

var waiveCmd = regexp.MustCompile(`/athel:waive \S+ \S+ \S+ until=\S+`)

// WaivePrompts are the /athel:waive prompts the developer types when an open card's recommended
// option tells them to waive: answering a card never waives anything (FR-BUILD-014).
func WaivePrompts(list map[string]any) []string {
	ds, _ := list["decisions"].([]any)
	var out []string
	for _, x := range ds {
		d, _ := x.(map[string]any)
		rec, _ := d["recommendation"].(map[string]any)
		opts, _ := d["options"].([]any)
		for _, o := range opts {
			opt, _ := o.(map[string]any)
			if d["kind"] != "card" || opt["key"] != rec["option"] {
				continue
			}
			c, _ := opt["consequence"].(string)
			for _, cmd := range waiveCmd.FindAllString(c, -1) {
				out = append(out, cmd+" '"+WaiveReason+"'")
			}
		}
	}
	return out
}
