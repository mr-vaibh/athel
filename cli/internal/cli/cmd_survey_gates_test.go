package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mr-vaibh/athel/cli/internal/conventions"
)

// surveyOf plans the gates of a folder holding files.
func surveyOf(t *testing.T, files map[string]string) surveyed {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := &runCtx{env: Env{Getenv: func(string) string { return "" }}}
	return r.plannedGates(conventions.Survey{}, dir)
}

func plannedOf(t *testing.T, s surveyed, id string) plannedGate {
	t.Helper()
	for _, g := range s.Gates {
		if g.Gate == id {
			return g
		}
	}
	t.Fatalf("no %s in %+v", id, s.Gates)
	return plannedGate{}
}

// TestPlannedGatesNode (M5.5-plan task 13): the survey says what each gate will run, from the
// declared dependencies, and which gate has no tool, so the plan can add it first.
func TestPlannedGatesNode(t *testing.T) {
	s := surveyOf(t, map[string]string{"package.json": `{"devDependencies":{"jest":"30","eslint":"10","typescript":"6"}}`, "package-lock.json": "{}", "tsconfig.json": "{}"})
	if s.Language != "node" || s.Install != "npm ci --ignore-scripts --no-audit --no-fund" || s.Audit != "npm audit --json" {
		t.Errorf("node repo: %+v", s)
	}
	for _, tc := range []struct{ gate, command, note string }{
		{"unit", "node_modules/.bin/jest --ci --json", ""},
		{"security-scan", "", "plan a task that adds the tool"},
		{"ac-tests", "", "computed by Athel"},
	} {
		if g := plannedOf(t, s, tc.gate); !strings.HasPrefix(g.Command, tc.command) || !strings.Contains(g.Note, tc.note) || (tc.command == "" && g.Command != "") {
			t.Errorf("%s: %+v", tc.gate, g)
		}
	}
}

func TestPlannedGatesPython(t *testing.T) {
	s := surveyOf(t, map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n", "requirements-dev.txt": "pytest==9.2.0\nRuff==0.17.6\npip_audit==2.10.1\n# a comment\n"})
	if s.Language != "python" || !strings.HasPrefix(s.Install, "python3 -m venv .venv && .venv/bin/pip install") || !strings.HasPrefix(s.Audit, ".venv/bin/pip-audit") {
		t.Errorf("python repo: %+v", s)
	}
	for _, tc := range []struct{ gate, command string }{
		{"build", ".venv/bin/python -m compileall"}, // the install step's venv has python
		{"lint", ".venv/bin/ruff check"},            // whatever its case in the requirements
		{"types", ""},                               // no mypy declared
	} {
		if g := plannedOf(t, s, tc.gate); !strings.HasPrefix(g.Command, tc.command) || (tc.command == "" && g.Command != "") {
			t.Errorf("%s: %+v", tc.gate, g)
		}
	}
}
