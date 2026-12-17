package runner

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"hz/internal/asks"
	"hz/internal/git"
	"hz/internal/store"
)

// after проводит завершившийся шаг в состояние задачи: коммит writer, новый круг, вопросы.
func (r *Runner) after(step store.Step) error {
	st := r.st()
	n := r.g.Nodes[step.Node]
	switch {
	case n == nil:
		return nil
	case n.Kind == "gate" && st.Status == "writing":
		if err := r.askHandoff(step); err != nil {
			return err
		}
	case n.Kind == "triage":
		if step.Result == "continue" {
			st.Round++
		}
	case n.Kind == "harness" && step.Status != "ok":
		if !r.asks.HasOpen("failed", step.Node) {
			r.asks.Add(asks.Ask{From: "system", Kind: "failed", Ref: step.Node, Worktree: st.Worktree,
				Text:    fmt.Sprintf("Шаг %s упал дважды: %s\nКаталог шага: %s", step.Node, step.Summary, r.run.Path(step.Dir)),
				Options: []string{"Продолжить", "Отменить задачу"}, Actions: []string{"retry", "cancel"},
				Log: r.run.Path(step.Dir, "stderr.log")})
			st.Status, st.Reason = "waiting", "шаг упал: "+step.Node
		}
	case isWriter(n) && step.Status == "ok":
		if err := r.writerDone(&step); err != nil {
			return err
		}
	}
	if r.d.Step != nil {
		r.d.Step(step)
	}
	return errors.Join(r.saveLedger(), r.asks.Save())
}

// askHandoff спрашивает, что делать после сдачи: на ревью, обратно к writer или отложить.
func (r *Runner) askHandoff(step store.Step) error {
	st := r.st()
	if r.asks.HasKind("handoff") {
		return nil
	}
	a := asks.Ask{From: "system", Kind: "handoff", Ref: step.Dir, Worktree: st.Worktree}
	if step.Status == "pass" {
		stat, err := git.ShortStat(st.Worktree, st.DiffBase())
		if err != nil {
			return err
		}
		a.Text = fmt.Sprintf("Сессия writer завершена: %s\nГейт зелёный, %s.\nЧто дальше?", orDash(stat), since(step.Started))
		a.Actions = []string{"review", "edit", "postpone"}
		a.Options = []string{"На ревью", "Вернуться к writer", "Отложить"}
	} else {
		a.Text = fmt.Sprintf("Гейт не прошёл: %s\nЛог: %s\nЧто дальше?", step.Summary, r.run.Path(step.Dir, "gate.log"))
		a.Actions = []string{"edit", "override", "postpone"}
		a.Options = []string{"Вернуть writer с логом", "Всё равно на ревью", "Отложить"}
		a.Log = r.run.Path(step.Dir, "gate.log")
	}
	r.asks.Add(a)
	return nil
}

// stuck спрашивает человека, когда лимит ребра исчерпан, а готовых узлов нет.
func (r *Runner) stuck() bool {
	st := r.st()
	for i := range r.g.Edges {
		e := &r.g.Edges[i]
		if e.Guard.Max <= 0 || st.Guards[e.Key()] < e.Guard.Max {
			continue
		}
		src, ok := r.run.Last(e.From)
		if !ok || !src.Finished() {
			continue
		}
		for _, to := range e.To {
			last, _ := r.run.Last(to)
			if src.Ended.After(last.Started) && (src.Result == e.When || (e.When == "" && src.Done())) && !r.asks.HasOpen("guard", e.Key()) {
				r.asks.Add(asks.Ask{From: "system", Kind: "guard", Ref: e.Key(), Worktree: st.Worktree,
					Text:    fmt.Sprintf("Шаг %s закончился «%s» %d раза подряд: лимит ребра исчерпан.\nЧто дальше?", e.From, e.When, e.Guard.Max),
					Options: []string{"Продолжить", "Отменить задачу"}, Actions: []string{"retry", "cancel"},
					Log: r.run.Path(src.Dir, "gate.log")})
				st.Status, st.Reason = "waiting", "исчерпан лимит: "+e.From+" → "+strings.Join(e.To, ", ")
				return true
			}
		}
	}
	return false
}

func since(t time.Time) string {
	d := time.Since(t).Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%d с", int(d.Seconds()))
	}
	return fmt.Sprintf("%d мин %d с", int(d.Minutes()), int(d.Seconds())%60)
}
