package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/mr-vaibh/athel/cli/internal/decisions"
	aerr "github.com/mr-vaibh/athel/cli/internal/errors"
	"github.com/mr-vaibh/athel/cli/internal/gates"
	"github.com/mr-vaibh/athel/cli/internal/quality"
	"github.com/mr-vaibh/athel/cli/internal/review"
)

// Doc 06's iterative review (FR-BUILD-007/008/010): the reviewer saves rounds, the developer
// fixes or disputes findings, and the review gate passes only when nothing blocks.

func cmdReviewTemplate(r *runCtx, args []string) (any, error) {
	return printTemplate(r, args, "review template", string(review.Template))
}

// cmdReviewRules lists the code quality standard's rule IDs that findings cite (doc 06).
func cmdReviewRules(r *runCtx, args []string) (any, error) {
	if _, err := parse(r.newFlags("review rules"), args, 0); err != nil {
		return nil, err
	}
	return quality.Rules, nil
}

// latestRound reads a task's newest round, or nil before the first. Rounds are numbered from 1
// with no gaps, and may go past MaxRounds once the developer allowed more.
func (r *runCtx) latestRound(g gateTask) (*review.Round, error) {
	dir := filepath.Join(g.s.WS.ChangeDir(g.c.ID), "reviews", g.task.ID)
	var last []byte
	n := 0
	for {
		b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("round-%d.yaml", n+1))) //nolint:gosec // a round file of the change folder; the task ID was checked against the approved plan
		if err != nil {
			break
		}
		last, n = b, n+1
	}
	if last == nil {
		return nil, nil
	}
	if err := r.registry().ValidateYAML(review.SchemaID, last); err != nil {
		return nil, err
	}
	var rd review.Round
	if err := yaml.Unmarshal(last, &rd); err != nil {
		return nil, aerr.Wrap(aerr.StateSchema, "round "+fmt.Sprint(n), err)
	}
	return &rd, nil
}

// roundLimit is the task's round limit: doc 06's 5, plus 5 more for each round-limit card the
// developer answered "allow more rounds" (FR-BUILD-010), up to review.RoundCeiling.
func (r *runCtx) roundLimit(g gateTask) (int, error) {
	dec, err := r.readDecisions(g.c.ID)
	if err != nil {
		return 0, err
	}
	limit := review.MaxRounds
	for _, e := range dec.Decisions {
		c := e.Card
		if c != nil && c.Answer != nil && c.Answer.Option == "b" && strings.HasPrefix(c.Question, roundLimitPrefix(g.task.ID)) {
			limit += review.MaxRounds
		}
	}
	return min(limit, review.RoundCeiling), nil
}

func (r *runCtx) saveRound(g gateTask, rd *review.Round) error {
	b, err := yaml.Marshal(rd)
	if err != nil {
		return aerr.Wrap(aerr.StateSchema, "encode the review round", err)
	}
	if err := r.registry().ValidateYAML(review.SchemaID, b); err != nil {
		return err
	}
	_, err = g.s.SaveChangeFile(g.c.ID, g.session, fmt.Sprintf("reviews/%s/round-%d.yaml", g.task.ID, rd.Round), b)
	return err
}

// cmdReviewSave saves the reviewer's next round of a task.
func cmdReviewSave(r *runCtx, args []string) (any, error) {
	if len(args) != 3 {
		return nil, usagef("usage: athel review save CHG-NNN T-NN -")
	}
	data, err := r.readBlock(args[2])
	if err != nil {
		return nil, err
	}
	g, err := r.gateTask(args[:2], "review save")
	if err != nil {
		return nil, err
	}
	var sub review.Submission
	if err := decodeStrict(data, &sub, "review"); err != nil {
		return nil, draftError(err, "review template")
	}
	for _, d := range sub.New {
		if err := checkLocations(g, d.Location); err != nil {
			return nil, err
		}
	}
	prev, err := r.latestRound(g)
	if err != nil {
		return nil, err
	}
	if err := r.fixesTouchTheirFiles(g, prev, sub); err != nil {
		return nil, err
	}
	head, err := r.gitOut(g.dir, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	return r.saveNextRound(g, prev, sub, strings.TrimSpace(head))
}

// saveNextRound saves the next round within the task's round limit, with QA's and security's
// findings folded in. The last allowed round that is not done ends the loop with a card at
// once, rather than on a next round nobody will run (doc 06: the task leaves the loop as a card).
func (r *runCtx) saveNextRound(g gateTask, prev *review.Round, sub review.Submission, head string) (*review.Round, error) {
	limit, err := r.roundLimit(g)
	if err != nil {
		return nil, err
	}
	next, err := review.Next(prev, sub, head, limit)
	if aerr.HasCode(err, aerr.BudgetRounds) {
		if _, cerr := r.raiseOnce(g.c.ID, roundLimitCard(g.task.ID, prev)); cerr != nil {
			return nil, cerr
		}
	}
	if err != nil {
		return nil, err
	}
	all, err := r.reportFindings(g)
	if err != nil {
		return nil, err
	}
	next.Fold(all)
	if err := r.saveRound(g, next); err != nil {
		return nil, err
	}
	if next.Round >= limit && !next.Done() {
		if _, err := r.raiseOnce(g.c.ID, roundLimitCard(g.task.ID, next)); err != nil {
			return nil, err
		}
	}
	return next, nil
}

// fixesTouchTheirFiles: the reviewer may verify a fix only if its commit is in the branch and
// changed the file the finding points at (M4-plan §10, verified needs a real fix).
func (r *runCtx) fixesTouchTheirFiles(g gateTask, prev *review.Round, sub review.Submission) error {
	if prev == nil {
		return nil
	}
	for _, res := range sub.Previous {
		i := slices.IndexFunc(prev.Findings, func(f review.Finding) bool { return f.ID == res.ID })
		if res.Status != review.Verified || i < 0 || prev.Findings[i].Status != review.Fixed {
			continue
		}
		f := prev.Findings[i]
		if _, err := r.gitOut(g.dir, "merge-base", "--is-ancestor", f.FixedIn, "HEAD"); err != nil {
			return aerr.New(aerr.StateInvalid, f.ID+"'s fix "+f.FixedIn+" is not a commit of this branch")
		}
		files, err := r.gitOut(g.dir, "diff-tree", "--root", "--no-commit-id", "-r", "--name-only", f.FixedIn)
		if err != nil {
			return err
		}
		if !slices.Contains(strings.Fields(files), review.LocationFile(f.Location)) {
			return aerr.New(aerr.StateInvalid, f.ID+"'s fix "+f.FixedIn+" does not change "+review.LocationFile(f.Location)+", where the finding is").
				WithNextAction("keep the finding open, or point it at the file the fix changed")
		}
	}
	return nil
}

// cmdReviewFix marks a finding of the latest round fixed by a commit of the branch.
func cmdReviewFix(r *runCtx, args []string) (any, error) {
	fs := r.newFlags("review fix")
	commit := fs.String("commit", "", "the commit that fixes it (required)")
	pos, err := parse(fs, args, 3)
	if err != nil {
		return nil, err
	}
	return r.changeRound(pos, func(g gateTask, rd *review.Round) error {
		sha, err := r.gitOut(g.dir, "rev-parse", "--verify", "--quiet", *commit+"^{commit}")
		if err != nil || *commit == "" {
			return aerr.New(aerr.StateInvalid, "--commit names no commit of this worktree")
		}
		return rd.Fix(pos[2], strings.TrimSpace(sha))
	})
}

// cmdReviewDispute marks a finding disputed; a second round of dispute raises a card with both
// arguments (doc 06 round rule 3).
func cmdReviewDispute(r *runCtx, args []string) (any, error) {
	fs := r.newFlags("review dispute")
	reason := fs.String("reason", "", "why the finding is wrong (required)")
	pos, err := parse(fs, args, 3)
	if err != nil {
		return nil, err
	}
	return r.changeRound(pos, func(g gateTask, rd *review.Round) error {
		if err := rd.Dispute(pos[2], *reason); err != nil {
			return err
		}
		if rd.Disputes(pos[2]) < 2 {
			return nil
		}
		i := slices.IndexFunc(rd.Findings, func(f review.Finding) bool { return f.ID == pos[2] })
		_, err := r.raiseOnce(g.c.ID, disputeCard(g.task.ID, rd.Findings[i]))
		return err
	})
}

func (r *runCtx) changeRound(pos []string, fn func(gateTask, *review.Round) error) (any, error) {
	g, err := r.gateTask(pos[:2], "review")
	if err != nil {
		return nil, err
	}
	rd, err := r.latestRound(g)
	if err != nil {
		return nil, err
	}
	if rd == nil {
		return nil, aerr.New(aerr.StateNotFound, "task "+g.task.ID+" has no review round yet")
	}
	if err := fn(g, rd); err != nil {
		return nil, err
	}
	return rd, r.saveRound(g, rd)
}

func cmdReviewShow(r *runCtx, args []string) (any, error) {
	g, err := r.taskFor(args, "review show", false)
	if err != nil {
		return nil, err
	}
	rd, err := r.latestRound(g)
	if err == nil && rd == nil {
		err = aerr.New(aerr.StateNotFound, "task "+g.task.ID+" has no review round yet")
	}
	return rd, err
}

// judgeReview is the review gate: the latest round approves and nothing blocks (never
// waivable; doc 06).
func (r *runCtx) judgeReview(g gateTask, o *gateOutcome) {
	rd, err := r.latestRound(g)
	var missing []string
	if err == nil {
		missing, err = r.unfolded(g, rd)
	}
	switch {
	case err != nil:
		o.Status, o.Summary = "unavailable", err.Error()
	case len(missing) > 0:
		o.Status, o.Summary = gates.Fail, "QA or security findings are not in a review round yet: "+strings.Join(missing, ", ")
		o.Details = []string{"the reviewer's next round takes them in: athel review save"}
	case rd == nil:
		o.Status, o.Summary = gates.Fail, "no review round yet"
	case !rd.Done():
		o.Status, o.Summary = gates.Fail, fmt.Sprintf("round %d is %s", rd.Round, rd.Verdict)
		for _, id := range rd.Blocking() {
			o.Details = append(o.Details, id+" blocks until verified (or, if major, waived by a human)")
		}
	}
}

// maxCardContext is decision@1's limit on a card's context.
const maxCardContext = 2000

// clip shortens s to at most n characters, marking the cut, so a card built from free text
// (a finding, a dispute) always fits its schema.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func roundLimitPrefix(task string) string { return "Task " + task + " reached " }

func roundLimitCard(task string, last *review.Round) decisions.Draft {
	context := "FR-BUILD-010: after 5 rounds the fix loop stops and asks instead of burning budget."
	if open := last.Blocking(); len(open) > 0 {
		context += " Still open: " + strings.Join(open, ", ") + ". A major finding can also be waived with a reason and an expiry: /athel:waive."
	}
	return decisions.Draft{
		Rule: "A6", Step: "build", Question: roundLimitPrefix(task) + fmt.Sprint(last.Round) + " review rounds. How should Athel go on?",
		Context: clip(context, maxCardContext),
		Options: []decisions.Option{
			{Key: "a", Label: "Stop the task and look at it yourself", Consequence: "Athel writes nothing more for " + task + " until you answer again"},
			{Key: "b", Label: "Allow more rounds", Consequence: "the loop continues; the open findings stay as they are"},
		},
		Recommendation: roundLimitAdvice(last),
		Default:        "a", DefaultSafe: true, Blocks: []string{task},
	}
}

// roundLimitAdvice recommends more rounds while the loop makes progress: every finding that
// still blocks was first raised in the last round, so each earlier one was fixed and verified.
// A finding open since an earlier round means the loop is stuck, and a human should look
// (ADR 040). With nothing blocking, the review is done and is not what holds the task (ADR 041).
// The default stays "stop", the safe choice.
func roundLimitAdvice(last *review.Round) decisions.Recommendation {
	blocking := last.Blocking()
	if len(blocking) == 0 {
		return decisions.Recommendation{Option: "b", Reason: "nothing in the review blocks the task; what holds it (red gates, a missing report) has its own limit, the identical-failure card"}
	}
	progress := true
	for _, f := range last.Findings {
		if slices.Contains(blocking, f.ID) && (len(f.History) == 0 || f.History[0].Round < last.Round) {
			progress = false
		}
	}
	if progress {
		return decisions.Recommendation{Option: "b", Reason: "every finding still open is new in round " + fmt.Sprint(last.Round) + ", and each earlier one was fixed and verified: the loop is making progress"}
	}
	return decisions.Recommendation{Option: "a", Reason: "a finding has stayed open across rounds: the task or the spec likely needs a human"}
}

func disputeCard(task string, f review.Finding) decisions.Draft {
	reviewer := f.Required
	for _, s := range f.History {
		if s.Status == review.Open && s.Note != "" {
			reviewer = s.Note
		}
	}
	return decisions.Draft{
		Rule: "A6", Step: "build", Question: "The reviewer and the developer disagree about " + f.ID + " in task " + task + ". Who is right?",
		Context: clip(f.ID+" ("+f.Severity+", "+f.Location+"): "+clip(f.Finding, 500)+" Reviewer: "+clip(reviewer, 700)+" Developer: "+clip(f.Dispute, 700), maxCardContext),
		Options: []decisions.Option{
			{Key: "a", Label: "The reviewer: fix it", Consequence: "the developer makes the fix the finding asks for"},
			{Key: "b", Label: "The developer: close the finding", Consequence: "the finding is closed by your decision, recorded with the card"},
		},
		Recommendation: decisions.Recommendation{Option: "a", Reason: "a reviewer's finding is the safer default until a human says otherwise"},
		Default:        "a", DefaultSafe: true, Blocks: []string{task},
	}
}

// identicalFailures reports whether the last three fix attempts were red with the same red gates
// and details (FR-BUILD-010: "3 identical failures in a row"). An attempt is a new head: runs
// again on the same commit try nothing new, so only the latest run of each head counts (ADR 034).
// Attempts are compared within the latest run's stage: a cheap run does not run the full gates,
// so its green does not mean a full-stage failure went away (ADR 039).
func identicalFailures(all []gateRun) bool {
	if len(all) == 0 {
		return false
	}
	stage := all[len(all)-1].Stage
	var runs []gateRun
	for _, run := range all {
		if run.Stage != stage {
			continue
		}
		if n := len(runs); n > 0 && runs[n-1].Head == run.Head {
			runs[n-1] = run
			continue
		}
		runs = append(runs, run)
	}
	if len(runs) < 3 {
		return false
	}
	sig := func(run gateRun) string {
		var b strings.Builder
		for _, o := range run.Results {
			if o.Status == gates.Fail || o.Status == "unavailable" {
				fmt.Fprintf(&b, "%s|%s|%s\n", o.Gate, o.Status, strings.Join(o.Details, ";"))
			}
		}
		return b.String()
	}
	last := runs[len(runs)-3:]
	first := sig(last[0])
	return first != "" && !last[0].Green && sig(last[1]) == first && sig(last[2]) == first
}

func identicalCard(task string) decisions.Draft {
	return decisions.Draft{
		Rule: "A6", Step: "build", Question: "Task " + task + "'s gates failed the same way three times in a row. How should Athel go on?",
		Context: "FR-BUILD-010: three identical failures in a row stop the fix loop; the developer agent is not getting closer.",
		Options: []decisions.Option{
			{Key: "a", Label: "Stop the task and look at it yourself", Consequence: "Athel writes nothing more for " + task + " until you answer again"},
			{Key: "b", Label: "Try once more", Consequence: "one more fix round; the counter starts again"},
		},
		Recommendation: decisions.Recommendation{Option: "a", Reason: "the same failure three times means the developer agent cannot fix it alone"},
		Default:        "a", DefaultSafe: true, Blocks: []string{task},
	}
}

// waiverOnly names the gates holding a full run when every one of them cannot run in the repo
// and is the developer's to waive (doc 06): no fix round can turn such a gate green, so the build
// asks at once instead of looping until the round and identical-failure limits. It is nil when any
// red gate is something the developer agent can fix, or one only a plan change or the security
// owner can unblock.
func waiverOnly(run gateRun, list []gates.Gate) []string {
	if run.Stage != gates.Full {
		return nil
	}
	var held []string
	for _, o := range run.Results {
		switch {
		case o.Status == gates.Pass || o.Status == gates.Skipped || o.Status == gates.Waived:
			continue
		case o.Status != "unavailable":
			return nil
		}
		i := slices.IndexFunc(list, func(g gates.Gate) bool { return g.ID == o.Gate })
		if i < 0 || list[i].Waivable != gates.Human {
			return nil
		}
		held = append(held, o.Gate)
	}
	return held
}

// waiverCard asks the developer about gates only a waiver gets past. Answering it waives nothing:
// a waiver is the developer's own /athel:waive (FR-BUILD-014), named here in full.
func waiverCard(change, task string, held []string, until string) decisions.Draft {
	var cmds []string
	for _, g := range held {
		cmds = append(cmds, "/athel:waive "+change+" "+task+" "+g+" until="+until+" '<your reason>'")
	}
	names := strings.Join(held, ", ")
	return decisions.Draft{
		Rule: "A6", Step: "build", Question: "Task " + task + " is green except " + names + ", which cannot run in this repo. How should Athel go on?",
		Context: "Doc 06: a gate with no tool for the repo is unavailable and blocks unless a human waives it. No fix round can turn it green, so the build stops here instead of spending rounds.",
		Options: []decisions.Option{
			{Key: "a", Label: "Waive it yourself", Consequence: "type " + strings.Join(cmds, " and ") + "; the waiver is listed in the PR body, and the next /athel:build goes on"},
			{Key: "b", Label: "Stop the task and change the plan", Consequence: "Athel writes nothing more for " + task + "; a plan change adds the tool to the repo first"},
		},
		Recommendation: decisions.Recommendation{Option: "a", Reason: "every gate that can run is green; " + names + " has no tool in this repo, so only a waiver or a new tool gets past it"},
		Default:        "b", DefaultSafe: true, Blocks: []string{task},
	}
}
