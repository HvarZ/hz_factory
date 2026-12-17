package runner

import (
	"fmt"
	"strings"
	"time"

	"hz/internal/contract"
	"hz/internal/git"
	"hz/internal/store"
)

func verdictSummary(v contract.Verdict) string {
	c := map[string]int{}
	for _, i := range v.Issues {
		c[i.Severity]++
	}
	var parts []string
	for _, s := range []string{"blocker", "major", "minor", "nit"} {
		if c[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c[s], s))
		}
	}
	if len(parts) == 0 {
		return v.Verdict
	}
	return v.Verdict + " · " + strings.Join(parts, ", ")
}

func reportSummary(rep contract.Report) string {
	if rep.Question != nil {
		return "writer question"
	}
	s := fmt.Sprintf("fixed %d, declined %d", len(rep.Fixes), len(rep.Declined))
	if len(rep.Assumptions) > 0 {
		s += fmt.Sprintf(", assumptions: %d", len(rep.Assumptions))
	}
	return s
}

// Report — итоги ревью: то, по чему человек принимает решение.
type Report struct {
	Status       string
	Rounds       int
	MaxRounds    int
	Total        int
	Counts       map[string]int // состояние замечания → сколько
	Blocking     []Remark
	Assumptions  []string
	UnaskedSafe  []string // изменения сверх задачи с оценкой safe
	Criteria     []string
	Proofs       []string // строки доказательств с отметкой по последнему гейту
	Scoped       bool
	Outside      []string
	DirtyReviews int
	Duration     time.Duration
	Warnings     []string
}

func (r *Runner) Report() Report {
	st := r.st()
	rep := Report{Status: st.Status, MaxRounds: st.MaxRounds, Total: len(r.led), Counts: map[string]int{},
		Assumptions: st.Assumptions, Criteria: st.Packet.Criteria, Scoped: len(st.Packet.Scope) > 0, Duration: st.Updated.Sub(st.Created)}
	rounds := map[int]bool{}
	for _, s := range st.Steps {
		n := r.g.Nodes[s.Node]
		if n == nil {
			continue
		}
		if s.Done() && n.Kind == "triage" {
			rounds[s.Round] = true
		}
		if s.Note != "" && !isWriter(n) {
			rep.DirtyReviews++
		}
	}
	rep.Rounds = len(rounds)
	for _, m := range r.led {
		rep.Counts[m.State]++
	}
	rep.Blocking = r.led.blocking(severities(r.g.Nodes[r.triageNode()]))
	for _, rev := range r.reviewers() {
		s, ok := r.run.LastDone(rev)
		if !ok {
			continue
		}
		var v contract.Verdict
		if err := r.readOutput(s, &v); err != nil {
			rep.Warnings = append(rep.Warnings, err.Error())
		} else {
			for _, c := range v.Changes {
				if c.Basis == "none" && c.Risk == "safe" {
					rep.UnaskedSafe = append(rep.UnaskedSafe, c.What+" — "+c.Why)
				}
			}
		}
	}
	if g, ok := r.run.Last("gate"); ok {
		var out gateOut
		if err := store.ReadJSON(r.run.Path(g.Dir, "output.json"), &out); err != nil {
			rep.Warnings = append(rep.Warnings, err.Error())
		} else {
			for _, it := range out.Items {
				if it.Name != "gate" {
					mark := "✕"
					if it.OK {
						mark = "✓"
					}
					rep.Proofs = append(rep.Proofs, "    "+mark+" "+it.Name)
				}
			}
		}
	}
	if st.BaseSHA == "" {
		rep.Warnings = append(rep.Warnings, "base SHA missing, comparing against branch "+st.Base)
	}
	if changed, err := git.ChangedFiles(st.Worktree, st.DiffBase()); err != nil {
		rep.Warnings = append(rep.Warnings, err.Error())
		rep.Scoped = false
	} else {
		rep.Outside = OutOfScope(changed, st.Packet.Scope)
	}
	return rep
}

// Lines печатает итоги текстом — для терминала в конце цикла и для hz report.
func (rep Report) Lines() []string {
	out := []string{fmt.Sprintf("review report · cycle %d of %d · findings: %d", rep.Rounds, rep.MaxRounds, rep.Total)}
	var parts []string
	for _, s := range []string{"confirmed", "accepted", "disputed", "escalated", "open", "fixed", "declined"} {
		if rep.Counts[s] > 0 {
			parts = append(parts, fmt.Sprintf("%s: %d", stateLabel[s], rep.Counts[s]))
		}
	}
	if len(parts) > 0 {
		out = append(out, "  "+strings.Join(parts, ", "))
	}
	for _, m := range rep.Blocking {
		out = append(out, fmt.Sprintf("  blocking: %s — %s", m.ID, m.Title))
	}
	for _, a := range rep.Assumptions {
		out = append(out, "  writer assumption: "+a)
	}
	for _, u := range rep.UnaskedSafe {
		out = append(out, "  safe change outside scope: "+u)
	}
	if len(rep.Proofs) > 0 {
		out = append(append(out, "  evidence:"), rep.Proofs...)
	}
	if rep.Scoped {
		if len(rep.Outside) > 0 {
			out = append(out, "  outside scope: "+strings.Join(rep.Outside, ", "))
		} else {
			out = append(out, "  all changes within scope")
		}
	}
	if rep.DirtyReviews > 0 {
		out = append(out, fmt.Sprintf("  reviewer modified the temporary worktree in %d steps", rep.DirtyReviews))
	}
	for _, w := range rep.Warnings {
		out = append(out, "  ⚠ "+w)
	}
	return out
}
