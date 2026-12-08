package runner

import (
	"encoding/json"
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

// writerInteractive открывает писаря в терминале человека и запоминает сессию.
func (r *Runner) writerInteractive(n *graph.Node, step *store.Step) error {
	st := r.st()
	hr := r.d.Harness[n.Harness]
	if hr == nil {
		return stepError(step, fmt.Sprintf("нет адаптера для харнеса %q", n.Harness))
	}
	prompt := openingMessage(st)
	if st.SessionID != "" {
		prompt = "" // в готовой сессии человек ведёт сам
	}
	os.WriteFile(r.run.Path(step.Dir, "prompt.md"), []byte(prompt), 0o644)
	sp := harness.Spec{Dir: r.run.Path(step.Dir), Node: step.Node, Round: st.Round, Worktree: st.Worktree, Prompt: prompt, Session: st.SessionID}
	if _, err := hr.Interactive(sp); err != nil {
		return stepError(step, "писарь завершился с ошибкой: "+err.Error())
	}
	if sess, err := hr.FindSession(st.Worktree); err == nil {
		step.Summary, step.Note = "сессия "+sess, sess
	} else {
		step.Summary = "сессия не найдена: hz attach откроет новую"
	}
	step.Status, step.Result = "ok", "ok"
	return nil
}

// writerDone коммитит работу писаря и проводит его отчёт в реестр.
func (r *Runner) writerDone(step *store.Step) error {
	st := r.st()
	if step.Mode == "interactive" && step.Note != "" {
		st.SessionID = step.Note
	}
	if step.Mode == "headless" {
		var rep contract.Report
		if b, err := os.ReadFile(r.run.Path(step.Dir, "output.json")); err == nil {
			json.Unmarshal(b, &rep)
		}
		r.led.applyReport(rep, st.Round)
		st.Assumptions = append(st.Assumptions, rep.Assumptions...)
		st.Answer = ""
		if rep.Question != nil {
			r.asks.Add(asks.Ask{From: "writer", Kind: "writer", Worktree: st.Worktree,
				Text:    fmt.Sprintf("Писарь не может продолжить: %s\nПочему: %s", rep.Question.Text, rep.Question.WhyBlocked),
				Options: rep.Question.Options})
			st.Status, st.Reason = "waiting", "вопрос писаря"
		}
	}
	_, changed, err := git.CommitAll(st.Worktree, "hz: писарь, круг "+strconv.Itoa(st.Round))
	if err != nil {
		return fmt.Errorf("коммит после писаря не удался: %w", err)
	}
	if changed {
		r.out("  ✓ коммит после писаря")
	}
	return nil
}
