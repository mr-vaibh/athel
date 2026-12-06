package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mr-vaibh/athel/cli/internal/audit"
	"github.com/mr-vaibh/athel/cli/internal/classify"
	aerr "github.com/mr-vaibh/athel/cli/internal/errors"
)

// installMarker records, in the worktree, which lockfile and steps the installed dependencies
// came from; Athel's worktrees ignore it, as they ignore the dependency folders themselves.
const installMarker = ".athel-install"

// installers may read the package registry during Athel's install step, and only there (owner's
// M5.5-plan Q1): a gate command or an agent that installs is still refused or asks.
var installers = map[string]bool{"npm": true, "pnpm": true, "yarn": true, "uv": true, "poetry": true, "pip": true, "pip3": true}

// installDeps gives the worktree the repo's locked dependencies before its gates run, so the
// repo's own tools can (M5.5-plan G7). It runs again only when the lockfile or the steps change.
// Each step passes the policy check, is logged with the gates and recorded in the audit trail;
// a step that fails stops the gates, since none of the repo's tools could run.
func (r *runCtx) installDeps(g gateTask) error {
	table, lang, facts, err := r.languageOf(g)
	if err != nil {
		return err
	}
	file, steps, ok := table.InstallKey(lang, facts)
	if !ok {
		return nil
	}
	key, err := installKey(g.dir, file, steps)
	if err != nil {
		return err
	}
	marker := filepath.Join(g.dir, installMarker)
	if old, err := os.ReadFile(marker); err == nil && string(old) == key { //nolint:gosec // Athel's own marker in its worktree
		return nil
	}
	var log strings.Builder
	defer func() {
		_, _ = g.s.SaveChangeFile(g.c.ID, g.session, "artifacts/gates/"+g.task.ID+"/install.log", []byte(log.String()))
	}()
	for _, step := range steps {
		if why := r.installRefusal(g.dir, step); why != "" {
			return aerr.New(aerr.ToolInstall, "Athel's policy does not let it install the dependencies: "+why)
		}
		exit, out, dur, err := r.runGateCommand(g.dir, step)
		log.WriteString("$ " + strings.Join(step, " ") + "\n" + out + "\n")
		r.auditInstall(g, step, dur, err == nil && exit == 0)
		if err != nil || exit != 0 {
			why := "exit " + strconv.Itoa(exit)
			if err != nil {
				why = err.Error()
			}
			return aerr.New(aerr.ToolInstall, strings.Join(step, " ")+" failed ("+why+"): "+strings.Join(tail(out), " | ")).
				WithNextAction("check the lockfile and the registry, then run the gates again; artifacts/gates/" + g.task.ID + "/install.log has the output")
		}
	}
	if err := os.WriteFile(marker, []byte(key), 0o600); err != nil {
		return aerr.Wrap(aerr.StateIO, "write "+marker, err)
	}
	return nil
}

// installKey hashes the lockfile and the steps.
func installKey(dir, file string, steps [][]string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, file)) //nolint:gosec // the lockfile the language table names, in Athel's worktree
	if err != nil {
		return "", aerr.Wrap(aerr.StateIO, "read "+file, err)
	}
	h := sha256.New()
	h.Write(b)
	for _, s := range steps {
		h.Write([]byte("\x00" + strings.Join(s, "\x01")))
	}
	return file + " " + hex.EncodeToString(h.Sum(nil)), nil
}

// installRefusal is gateRefusal with one exception: a package manager may read the registry.
func (r *runCtx) installRefusal(dir string, argv []string) string {
	pol, _ := r.policySet() // as gateRefusal: a broken policy leaves nil, and the classifier knows no tools.yaml
	return refusal(pol, dir, argv, func(a classify.Action) bool {
		return a.Tier == classify.R1 && installers[a.Tool]
	})
}

func (r *runCtx) auditInstall(g gateTask, step []string, dur time.Duration, ok bool) {
	kind, result := audit.KindToolCompleted, audit.ResultOK
	if !ok {
		kind, result = audit.KindToolFailed, audit.ResultError
	}
	us := dur.Microseconds()
	_, _ = g.s.AuditLog().Append(audit.Record{Kind: kind, Session: audit.Str(g.session), Change: audit.Str(g.c.ID), Task: audit.Str(g.task.ID),
		Tool: audit.Str("install"), Action: audit.Str(strings.Join(step, " ")), Tier: audit.Str(string(classify.R1)), DurationUS: &us, Result: result})
}
