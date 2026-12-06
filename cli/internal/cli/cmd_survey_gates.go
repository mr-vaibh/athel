package cli

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mr-vaibh/athel/cli/internal/conventions"
	"github.com/mr-vaibh/athel/cli/internal/gates"
)

// surveyed is a repo's survey with what its gates will run (M5.5-plan task 13): the architect
// sees before planning which gate has no tool, so the plan can add it first (doc 06: a repo with
// no test command gets a task that adds a test harness) instead of the build finding out.
type surveyed struct {
	conventions.Survey
	Language string        `json:"language"`
	Install  string        `json:"install"`
	Audit    string        `json:"audit"`
	Gates    []plannedGate `json:"gates"`
}

type plannedGate struct {
	Gate    string `json:"gate"`
	Command string `json:"command"`
	Note    string `json:"note,omitempty"`
}

// requirement is a pinned or named package on a requirements line.
var requirement = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)`)

// plannedGates is what each gate will run in the repo at dir. A clone has no installed tools yet,
// so the declared dependencies stand for what the install step will put there.
func (r *runCtx) plannedGates(s conventions.Survey, dir string) surveyed {
	out := surveyed{Survey: s, Gates: []plannedGate{}}
	table := gates.Builtin()
	if st, err := r.storeFor(); err == nil {
		if cfg, err := r.readGatesConfig(st); err == nil {
			if t, err := table.With(cfg.Languages); err == nil {
				table = t
			}
		}
	}
	files, _ := topFiles(dir)
	facts := declaredFacts(dir)
	for _, f := range files {
		facts.Files[f] = true
	}
	out.Language = table.Detect(files)
	if out.Language == gates.Python {
		facts.Bins["python"] = true // the install step's .venv has it
	}
	if steps := table.InstallFor(out.Language, facts); len(steps) > 0 {
		out.Install = joinSteps(steps)
	}
	if a, ok := table.AuditFor(out.Language, facts); ok {
		out.Audit = strings.Join(a.Command, " ")
	}
	for _, g := range table.Defaults(out.Language, facts) {
		pg := plannedGate{Gate: g.ID, Command: strings.Join(g.Command, " ")}
		switch {
		case g.Builtin:
			pg.Note = "computed by Athel"
		case len(g.Command) == 0:
			pg.Note = "no command for this repo: the gate is unavailable and blocks unless waived (doc 06); plan a task that adds the tool, or raise a card"
		}
		out.Gates = append(out.Gates, pg)
	}
	return out
}

// declaredFacts are repoFacts with the declared dependencies standing for installed tools.
func declaredFacts(dir string) gates.Repo {
	facts := repoFacts(dir)
	for d := range facts.Deps {
		facts.Bins[d] = true
	}
	for _, name := range []string{"requirements-dev.txt", "requirements.txt"} {
		f, err := os.Open(filepath.Join(dir, name)) //nolint:gosec // a fixed name in Athel's cache clone, only read
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if m := requirement.FindStringSubmatch(strings.TrimSpace(sc.Text())); m != nil {
				facts.Bins[strings.ToLower(strings.ReplaceAll(m[1], "_", "-"))] = true
			}
		}
		_ = f.Close()
	}
	return facts
}

func joinSteps(steps [][]string) string {
	parts := make([]string, len(steps))
	for i, s := range steps {
		parts[i] = strings.Join(s, " ")
	}
	return strings.Join(parts, " && ")
}
