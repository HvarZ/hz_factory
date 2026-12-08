package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"hz/internal/asks"
	"hz/internal/contract"
	"hz/internal/graph"
	"hz/internal/store"
)

type triageOut struct {
	Decision string   `json:"decision"`
	Outcome  string   `json:"outcome"` // converged | escalated | exhausted
	Blocking []string `json:"blocking"`
}

// triage обновляет реестр по вердиктам и решает: continue или done. Модель не вызывается.
func (r *Runner) triage(step *store.Step) string {
	st := r.st()
	if !r.redecide {
		for _, e := range r.g.Into(step.Node) {
			s, ok := r.run.LastDone(e.From)
			if !ok {
				continue
			}
			var v contract.Verdict
			if b, err := os.ReadFile(r.run.Path(s.Dir, "output.json")); err != nil || json.Unmarshal(b, &v) != nil {
				continue
			}
			r.led.applyPrevious(e.From, v.Previous, st.Round)
			for _, iss := range v.Issues {
				r.led.add(e.From, st.Round, iss)
			}
		}
	}
	r.redecide = false
	blocking := r.led.blocking(severities(r.g.Nodes[step.Node]))
	decision, outcome, why := "done", "converged", ""
	switch {
	case len(r.led.byState("escalated")) > 0:
		outcome, why = "escalated", "спор по блокеру"
		for _, m := range r.led.byState("escalated") {
			if !r.asks.HasOpen("dispute", m.ID) {
				r.asks.Add(disputeAsk(m, st.Worktree))
			}
		}
	case len(blocking) > 0:
		if st.Round >= st.MaxRounds {
			outcome, why = "exhausted", "круги кончились"
			if !r.asks.HasOpen("exhausted", step.Node) {
				r.asks.Add(exhaustedAsk(blocking, st))
			}
		} else {
			decision = "continue"
		}
	}
	ids := []string{}
	for _, m := range blocking {
		ids = append(ids, m.ID)
	}
	store.WriteJSON(r.run.Path(step.Dir, "output.json"), triageOut{Decision: decision, Outcome: outcome, Blocking: ids})

	if decision == "continue" {
		step.Summary = fmt.Sprintf("continue · блокирующих %d", len(blocking))
		r.out("  ▸ писарь исправляет, блокирующих: %d", len(blocking))
	} else {
		step.Summary, st.Status, st.Outcome = "done · сошлось", "done", outcome
		if outcome != "converged" {
			step.Summary, st.Status, st.Reason = "done · "+why, "waiting", why
		}
	}
	return decision
}

// severities — что тормозит цикл; по умолчанию blocker и major.
func severities(n *graph.Node) []string {
	if n == nil || len(n.Blocking) == 0 {
		return []string{"blocker", "major"}
	}
	return n.Blocking
}

func disputeAsk(m Remark, worktree string) asks.Ask {
	return asks.Ask{From: "triage", Kind: "dispute", Ref: m.ID, Worktree: worktree,
		Text:    fmt.Sprintf("Спор по блокеру %s: %s\n  писарь:  %s\n  ревьюер: %s", m.ID, m.Title, orDash(m.Writer), orDash(m.Reviewer)),
		Options: []string{"Принять позицию писаря", "Принять позицию ревьюера", "Ещё круг с обоими аргументами", "Отменить задачу"}}
}

func exhaustedAsk(blocking []Remark, st *store.State) asks.Ask {
	var list []string
	for _, m := range blocking {
		list = append(list, "  - "+m.ID+": "+m.Title)
	}
	return asks.Ask{From: "triage", Kind: "exhausted", Ref: "triage", Worktree: st.Worktree,
		Text:    fmt.Sprintf("Круги кончились: %d из %d, блокирующие замечания остались:\n%s", st.Round, st.MaxRounds, strings.Join(list, "\n")),
		Options: []string{"Ещё круги (+2)", "Взять на себя", "Отменить задачу"}}
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
