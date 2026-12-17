package runner

import (
	"fmt"

	"hz/internal/contract"
)

// Remark — замечание reviewer с историей. Состояния и переходы — в docs/03-contract.md.
type Remark struct {
	ID        string   `json:"id"` // <узел>-r<круг>-<номер>
	Node      string   `json:"node"`
	Round     int      `json:"round"`
	Kind      string   `json:"kind"`
	Severity  string   `json:"severity"`
	File      string   `json:"file"`
	Line      int      `json:"line,omitempty"`
	Title     string   `json:"title"`
	Rationale string   `json:"rationale"`
	Suggested string   `json:"suggested_fix,omitempty"`
	State     string   `json:"state"`
	Streak    int      `json:"streak,omitempty"`   // сколько раз подряд reviewer остался при своём
	Writer    string   `json:"writer,omitempty"`   // причина, по которой writer отказался исправлять
	Reviewer  string   `json:"reviewer,omitempty"` // последний довод reviewer в споре
	History   []string `json:"history"`
}

type ledger []Remark

var stateLabel = map[string]string{
	"open":      "open",
	"fixed":     "awaiting verification",
	"declined":  "declined, awaiting verification",
	"confirmed": "fixed",
	"accepted":  "explanation accepted",
	"disputed":  "disputed",
	"escalated": "needs a decision",
}

func (m *Remark) hist(round int, s string) {
	m.History = append(m.History, fmt.Sprintf("cycle %d: %s", round, s))
}

func (l *ledger) add(node string, round int, iss contract.Issue) {
	n := 0
	for _, m := range *l {
		if m.Node == node && m.Round == round {
			n++
		}
	}
	*l = append(*l, Remark{ID: fmt.Sprintf("%s-r%d-%d", node, round, n+1), Node: node, Round: round, Kind: iss.Kind,
		Severity: iss.Severity, File: iss.File, Line: iss.Line, Title: iss.Title, Rationale: iss.Rationale,
		Suggested: iss.SuggestedFix, State: "open"})
}

// get возвращает замечание по id; указатель жив, пока реестр не растёт.
func (l ledger) get(id string) *Remark {
	for i := range l {
		if l[i].ID == id {
			return &l[i]
		}
	}
	return nil
}

// blocking — открытые или оспариваемые замечания блокирующих серьёзностей.
func (l ledger) blocking(sev []string) []Remark {
	var out []Remark
	for _, m := range l {
		if (m.State == "open" || m.State == "disputed") && has(sev, m.Severity) {
			out = append(out, m)
		}
	}
	return out
}

func (l ledger) byReviewer(node string) []Remark {
	var out []Remark
	for _, m := range l {
		if m.Node == node {
			out = append(out, m)
		}
	}
	return out
}

// hasUnasked проверяет, что на файл уже есть живое замечание сверх задачи.
func (l ledger) hasUnasked(file string) bool {
	for _, m := range l {
		if m.Kind == "unasked" && m.File == file && m.State != "confirmed" && m.State != "accepted" {
			return true
		}
	}
	return false
}

func (l ledger) byState(state string) []Remark {
	var out []Remark
	for _, m := range l {
		if m.State == state {
			out = append(out, m)
		}
	}
	return out
}

// applyReport проводит отчёт writer: fixes и declined меняют состояние замечания.
func (l *ledger) applyReport(rep contract.Report, round int) {
	for _, f := range rep.Fixes {
		if m := l.get(f.ID); m != nil && (m.State == "open" || m.State == "disputed") {
			m.State, m.Streak = "fixed", 0
			m.hist(round, "writer fixed: "+f.What)
		}
	}
	for _, d := range rep.Declined {
		if m := l.get(d.ID); m != nil && (m.State == "open" || m.State == "disputed") {
			m.State, m.Writer = "declined", d.Reason
			m.hist(round, "writer declined: "+d.Reason)
		}
	}
}

// applyPrevious проводит статусы, которые reviewer дал своим прежним замечаниям.
func (l *ledger) applyPrevious(node string, prev []contract.Prev, round int) {
	for _, p := range prev {
		m := l.get(p.ID)
		if m == nil || m.Node != node {
			continue // чужие замечания не трогаем
		}
		switch p.Status {
		case "fixed":
			if m.State == "fixed" {
				m.State = "confirmed"
			}
		case "still_open":
			if m.State == "fixed" {
				m.State = "open"
			}
		case "explanation_accepted":
			if m.State == "declined" {
				m.State = "accepted"
			}
		case "still_disputed":
			if m.State == "declined" {
				m.Streak++
				m.State = "disputed"
				if m.Streak >= 2 { // два круга подряд — решает человек или объяснение writer
					if m.Severity == "blocker" {
						m.State = "escalated"
					} else {
						m.State = "accepted"
					}
				}
			}
		}
		if p.Comment != "" {
			m.Reviewer = p.Comment
		}
		m.hist(round, node+": "+p.Status+" "+p.Comment)
	}
}
