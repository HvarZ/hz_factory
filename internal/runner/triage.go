package runner

import (
	"fmt"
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
func (r *Runner) triage(step *store.Step) (string, error) {
	st := r.st()
	// Сначала проверяем все ответы. Ошибка чтения не должна менять реестр.
	if !r.redecide {
		reviewers := r.reviewers()
		verdicts := make([]contract.Verdict, len(reviewers))
		for i, name := range reviewers {
			s, ok := r.run.Last(name)
			if !ok || !s.Done() || s.Round != st.Round {
				return "", fmt.Errorf("missing result for %s in cycle %d", name, st.Round)
			}
			if err := r.readOutput(s, &verdicts[i]); err != nil {
				return "", fmt.Errorf("check the result for %s and retry hz review %s: %w", name, st.ID, err)
			}
		}
		for i, v := range verdicts {
			r.led.applyPrevious(reviewers[i], v.Previous, st.Round)
			for _, iss := range v.Issues {
				r.led.add(reviewers[i], st.Round, iss)
			}
		}
	}
	r.redecide = false
	blocking := r.led.blocking(severities(r.g.Nodes[step.Node]))
	decision, outcome, why := "done", "converged", ""
	switch {
	case r.g.Nodes[step.Node].Mode == "collect":
		outcome = "collected"
	case len(r.led.byState("escalated")) > 0:
		outcome, why = "escalated", "disputed blocker"
		for _, m := range r.led.byState("escalated") {
			if !r.asks.HasOpen("dispute", m.ID) {
				r.asks.Add(disputeAsk(m, st.Worktree))
			}
		}
	case len(blocking) > 0:
		if st.Round >= st.MaxRounds {
			outcome, why = "exhausted", "cycle limit reached"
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
	if err := store.WriteJSON(r.run.Path(step.Dir, "output.json"), triageOut{Decision: decision, Outcome: outcome, Blocking: ids}); err != nil {
		return "", err
	}

	if decision == "continue" {
		step.Summary = fmt.Sprintf("continue · blocking findings: %d", len(blocking))
		r.out("  ▸ writer fixing issues · blocking findings: %d", len(blocking))
	} else {
		step.Summary, st.Status, st.Outcome = "done · review complete", "done", outcome
		if outcome == "collected" {
			step.Summary = fmt.Sprintf("Findings collected: %d", len(r.led))
		}
		if outcome == "collected" || outcome == "converged" {
			for _, edge := range r.g.Edges {
				if edge.From == step.Node && edge.When == "done" {
					st.Status = "review"
				}
			}
		} else {
			step.Summary, st.Status, st.Reason = "done · "+why, "waiting", why
		}
	}
	return decision, nil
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
		Text:    fmt.Sprintf("Disputed blocker %s: %s\n  writer:  %s\n  reviewer: %s", m.ID, m.Title, orDash(m.Writer), orDash(m.Reviewer)),
		Actions: []string{"accept_writer", "accept_reviewer", "repeat", "cancel"},
		Options: []string{"Agree with writer", "Agree with reviewer", "Repeat with both arguments", "Cancel task"}}
}

func exhaustedAsk(blocking []Remark, st *store.State) asks.Ask {
	var list []string
	for _, m := range blocking {
		list = append(list, "  - "+m.ID+": "+m.Title)
	}
	return asks.Ask{From: "triage", Kind: "exhausted", Ref: "triage", Worktree: st.Worktree,
		Text:    fmt.Sprintf("Cycle limit reached (%d of %d). Blocking findings remain:\n%s", st.Round, st.MaxRounds, strings.Join(list, "\n")),
		Actions: []string{"extend", "take", "cancel", "finish"},
		Options: []string{"Add two cycles", "Take over", "Cancel task", finishOption}}
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
