// Package m55gates is M5.5's scripted proof (M5.5-plan task 12): one change across the shop's
// TypeScript and Python services, taken through the real CLI with no model. Every gate runs the
// repos' own tools, installed from their lockfiles by Athel's install step: node --test in
// payments, Jest in notifications, pytest, ruff and mypy in loyalty. A task is done only when its
// full gate run is green, as for Go.
package m55gates

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mr-vaibh/athel/tests/internal/evalkit"
)

const (
	change  = "CHG-001"
	session = "sess-m55"
)

type run struct {
	t  *testing.T
	sb *evalkit.Sandbox
}

func (r *run) athel(stdin string, args ...string) map[string]any {
	r.t.Helper()
	out, err := r.sb.Athel(stdin, append([]string{"--json", "--session", session}, args...)...)
	if err != nil {
		r.t.Fatalf("athel %v: %v\n%s", args, err, out)
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		r.t.Fatal(err)
	}
	return env.Data
}

func (r *run) to(state, by string) {
	r.t.Helper()
	r.athel("", "state", "transition", change, "--to", state, "--by", by, "--reason", "m55 scenario")
}

func (r *run) prompt(text string) {
	r.t.Helper()
	in, _ := json.Marshal(map[string]any{"session_id": session, "prompt_id": "p-" + text, "prompt": text, "cwd": r.sb.WS}) // strings always encode
	if _, err := r.sb.Athel(string(in), "hook", "user-prompt-submit"); err != nil {
		r.t.Fatal(err)
	}
}

// commit writes files in Athel's worktree of repo and commits them with the task's trailers.
func (r *run) commit(repo, task, msg string, files map[string]string) {
	r.t.Helper()
	tree := filepath.Join(r.sb.WS, "repos", repo+"@"+change)
	for name, body := range files {
		p := filepath.Join(tree, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
	full := fmt.Sprintf("%s\n\nAthel-Change: %s\nAthel-Task: %s", msg, change, task)
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", full}} {
		cmd := exec.Command("git", append([]string{"-C", tree}, args...)...)
		cmd.Env = []string{"PATH=" + r.sb.SessionPath(), "HOME=" + r.sb.Home, "ATHEL_HOME=" + r.sb.AthelHome}
		if out, err := cmd.CombinedOutput(); err != nil {
			r.t.Fatalf("git %v in %s: %v\n%s", args, repo, err, out)
		}
	}
}

// task builds one task as the build loop does and requires its full gate run to be green.
func (r *run) task(id, repo, msg, test, suite string, files map[string]string) {
	r.t.Helper()
	r.athel("", "state", "enter", change, "build", "--task", id)
	r.athel("", "gate", "baseline", change, id)
	r.commit(repo, id, msg, files)
	r.athel(fmt.Sprintf("cases: [{category: boundary, file: %s, name: edge, result: pass}]\nsuite: {command: %s, result: pass}\ngaps: []\nfindings: []\n", test, suite),
		"qa", "save", change, id, "-")
	r.athel("checked: [input validation]\nfindings: []\n", "security", "save", change, id, "-")
	r.athel("verdict: approved\n", "review", "save", change, id, "-")
	if out, err := r.sb.Athel("", "--json", "--session", session, "gate", "run", "--stage", "full", change, id); err != nil {
		show := r.athel("", "gate", "show", change, id)
		runs := show["runs"].([]any)
		var logs string
		for _, res := range runs[len(runs)-1].(map[string]any)["results"].([]any) {
			m := res.(map[string]any)
			if p, ok := m["output"].(string); ok && m["status"] == "fail" {
				b, _ := os.ReadFile(filepath.Join(r.sb.WS, ".athel", "changes", change, p))
				logs += fmt.Sprintf("--- %s %v\n%s\n", m["gate"], m["details"], b)
			}
		}
		r.t.Fatalf("%s (%s) gates not green: %s\n%s", id, repo, out, logs)
	}
	show := r.athel("", "gate", "show", change, id)
	runs := show["runs"].([]any)
	for _, res := range runs[len(runs)-1].(map[string]any)["results"].([]any) {
		m := res.(map[string]any)
		if m["status"] == "unavailable" {
			r.t.Errorf("%s: %s is unavailable: %v", id, m["gate"], m["summary"])
		}
	}
	r.athel("", "build", "done", change, id)
	r.athel("", "state", "exit", change, "build", "--result", "ok")
}

func TestTypeScriptAndPythonGates(t *testing.T) {
	if testing.Short() {
		t.Skip("installs the fixture's npm and PyPI dependencies and runs every gate in three repos")
	}
	for _, tool := range []string{"node", "npm", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("the scenario runs every gate: %s must be on PATH (docs/context/environment.md)", tool)
		}
	}
	repo, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	tl, err := evalkit.BuildTools(repo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sb, err := evalkit.NewSandbox(t.TempDir(), tl)
	if err != nil {
		t.Fatal(err)
	}
	r := &run{t: t, sb: sb}
	r.specify()
	for _, name := range repos {
		r.athel("", "git", "preflight", change, name)
	}
	r.to("building", "athel")
	r.task("T-01", "payments", "feat(payments): refund a charge", "test/refund.test.ts", "npm test", paymentsRefund)
	r.task("T-02", "notifications", "feat(notifications): forget a deleted user's phone", "test/userDeleted.test.ts", "npm test", notificationsDeleted)
	r.task("T-03", "loyalty", "feat(loyalty): double points on a customer's birthday", "tests/test_bonus.py", "pytest", loyaltyBonus)
	if next := r.athel("", "build", "next", change); next["next"] != "" {
		t.Fatalf("every task is done: %v", next)
	}
}
