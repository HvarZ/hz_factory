package runner

import (
	"fmt"
	"os"
	"strconv"

	"hz/internal/asks"
	"hz/internal/contract"
	"hz/internal/git"
	"hz/internal/graph"
	"hz/internal/harness"
	"hz/internal/store"
)

// writerInteractive открывает writer в терминале человека и запоминает сессию.
func (r *Runner) writerInteractive(n *graph.Node, step *store.Step) error {
	st := r.st()
	hr, ok := r.d.Harness[n.Harness].(harness.Terminal)
	if !ok {
		return stepError(step, fmt.Sprintf("no adapter for harness %q", n.Harness))
	}
	prompt := openingMessage(st)
	if st.SessionID != "" {
		prompt = "" // в готовой сессии человек ведёт сам
	}
	if err := os.WriteFile(r.run.Path(step.Dir, "prompt.md"), []byte(prompt), 0o644); err != nil {
		return err
	}
	sp := harness.Spec{Dir: r.run.Path(step.Dir), Node: step.Node, Round: st.Round, Worktree: st.Worktree, Prompt: prompt, Session: st.SessionID}
	if _, err := hr.Interactive(sp); err != nil {
		return stepError(step, "writer failed: "+err.Error())
	}
	if sess, err := hr.FindSession(st.Worktree); err == nil {
		step.Summary, step.Note = "session "+sess, sess
	} else {
		step.Summary = "session not found. hz attach will start a new one"
	}
	step.Status, step.Result = "ok", "ok"
	return nil
}

// writerDone коммитит работу writer и проводит его отчёт в реестр.
func (r *Runner) writerDone(step *store.Step) error {
	st := r.st()
	if step.Mode == "interactive" && step.Note != "" {
		st.SessionID = step.Note
	}
	if step.Mode == "headless" {
		var rep contract.Report
		if err := r.readOutput(*step, &rep); err != nil {
			return err
		}
		r.led.applyReport(rep, st.Round)
		st.Assumptions = append(st.Assumptions, rep.Assumptions...)
		st.Answer = ""
		if rep.Question != nil {
			r.asks.Add(asks.Ask{From: "writer", Kind: "writer", Worktree: st.Worktree,
				Text:    fmt.Sprintf("Writer blocked: %s\nReason: %s", rep.Question.Text, rep.Question.WhyBlocked),
				Options: rep.Question.Options})
			st.Status, st.Reason = "waiting", "writer question"
		}
	}
	_, changed, err := git.CommitAll(st.Worktree, "hz: writer, cycle "+strconv.Itoa(st.Round))
	if err != nil {
		return fmt.Errorf("could not commit writer changes: %w", err)
	}
	if changed {
		r.out("  ✓ Committed writer changes")
	}
	return nil
}
