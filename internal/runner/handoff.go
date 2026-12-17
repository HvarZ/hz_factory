package runner

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"hz/internal/contract"
	"hz/internal/git"
	"hz/internal/store"
)

const finishOption = "Завершить вручную"

// Finish закрывает задачу по решению человека. Вердикт триажа остаётся
// в результате шага, а замечания сохраняют свои исходные статусы.
func (r *Runner) Finish() error {
	st := r.st()
	finished := st.Status == "done" && st.Outcome == "manual"
	if st.MR != nil || st.Publication != nil || st.PendingWriter != "" {
		return errors.New("нельзя завершить задачу с MR, публикацией или ожидаемым отчётом writer")
	}
	open := r.asks.Open()
	if len(open) > 1 || len(open) == 1 && open[0].Kind != "exhausted" {
		return errors.New("сначала ответь на открытые вопросы")
	}
	if !finished {
		if st.Status != "taken" && !(st.Status == "waiting" && st.Outcome == "exhausted" && len(open) == 1) {
			return errors.New("завершить вручную можно после исчерпания циклов или выбора «Взять на себя»")
		}
		st.Status, st.Outcome, st.Reason = "done", "manual", "Завершена вручную"
		if err := r.run.Save(); err != nil {
			return err
		}
	}
	// Если запись ответа прервалась, повторный finish допишет только его.
	if len(open) == 1 {
		r.asks.Answer(open[0].ID, finishOption)
		return r.asks.Save()
	}
	return nil
}

// Returned принимает отчёт от уже открытого writer. Второй процесс Codex не нужен.
func (r *Runner) Returned(previous string, report contract.Report, advance func() error) error {
	st := r.st()
	name := st.PendingWriter
	if !st.External || name == "" || st.Status != "waiting" || r.g.Nodes[name] == nil || !isWriter(r.g.Nodes[name]) {
		return errors.New("задача не ждёт текущего writer")
	}
	seen := map[string]bool{}
	check := func(id string) error {
		m := r.led.get(id)
		if m == nil || seen[id] || (m.State != "open" && m.State != "disputed") {
			return fmt.Errorf("замечание %s не открыто или повторяется", id)
		}
		seen[id] = true
		return nil
	}
	for _, f := range report.Fixes {
		if err := check(f.ID); err != nil {
			return err
		}
	}
	for _, f := range report.Declined {
		if err := check(f.ID); err != nil {
			return err
		}
	}
	for _, m := range r.led.blocking(severities(r.g.Nodes[r.triageNode()])) {
		if !seen[m.ID] {
			return fmt.Errorf("добавь в --report исправление или объяснение для %s", m.ID)
		}
	}
	if err := advance(); err != nil {
		return err
	}
	now := time.Now()
	step := store.Step{Node: name, Mode: "external", Started: now, Ended: now, Round: st.Round, Status: "ok", Result: "ok", Summary: reportSummary(report),
		Dir: fmt.Sprintf("nodes/%s/r%d-%d", name, st.Round, r.run.Count(name, st.Round)+1)}
	if err := os.MkdirAll(r.run.Path(step.Dir), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(r.run.Path(step.Dir, "head"), []byte(previous), 0600); err != nil {
		return err
	}
	if err := store.WriteJSON(r.run.Path(step.Dir, "output.json"), report); err != nil {
		return err
	}
	r.led.applyReport(report, st.Round)
	st.Steps = append(st.Steps, step)
	st.PendingWriter, st.Status, st.Reason = "", "review", ""
	st.Answer = ""
	if err := r.saveLedger(); err != nil {
		return err
	}
	return r.run.Save()
}

// Граф только готовит материалы. Отправку подтверждают после завершения ревью.
func (r *Runner) preparePublication(step *store.Step, kind string) error {
	st := r.st()
	head, err := git.HEAD(st.Worktree)
	if err != nil {
		return err
	}
	for _, rev := range r.reviewers() {
		s, ok := r.run.LastDone(rev)
		if !ok || s.Round != st.Round || s.ReviewSHA != head {
			return errors.New("версия изменилась после ревью, нужна повторная проверка")
		}
	}
	if st.Outcome != "converged" && st.Outcome != "collected" {
		return errors.New("нет завершённого триажа")
	}
	p := &store.Publication{Kind: kind, SHA: head, Title: "Draft: " + st.Title, Body: st.Packet.Task}
	if kind == "gitlab.comments" {
		if st.MR == nil || st.MR.Head != head {
			return errors.New("нет данных проверенной версии MR")
		}
		seen := map[string]bool{}
		for _, m := range r.led.blocking(severities(r.g.Nodes[r.triageNode()])) {
			key := fmt.Sprintf("%s:%d:%s", m.File, m.Line, strings.ToLower(strings.TrimSpace(m.Title)))
			if seen[key] {
				continue
			}
			seen[key] = true
			body := fmt.Sprintf("**%s** · %s\n\n%s", m.Severity, m.Title, m.Rationale)
			if m.Suggested != "" {
				body += "\n\n" + m.Suggested
			}
			p.Comments = append(p.Comments, store.Comment{ID: m.ID, File: m.File, Line: m.Line, Body: body})
		}
		if len(p.Comments) == 0 {
			st.Status = "done"
			step.Summary = "Нет замечаний для публикации"
			return nil
		}
		step.Summary = fmt.Sprintf("Проверь комментарии к MR · %d", len(p.Comments))
		if st.CodexComments {
			step.Summary = fmt.Sprintf("Замечаний для исходной сессии Codex · %d", len(p.Comments))
		}
	} else {
		if st.MR != nil || st.Outcome != "converged" {
			return errors.New("для Draft MR требуется завершённый цикл исправлений")
		}
		var checks []string
		for _, s := range st.Steps {
			if s.Round == st.Round && slices.Contains([]string{"ok", "pass"}, s.Status) {
				checks = append(checks, "- "+s.Node+" · "+s.Summary)
			}
		}
		p.Body += "\n\n### Проверки\n" + strings.Join(checks, "\n")
		step.Summary = "Проверь Draft MR перед публикацией"
	}
	st.Publication, st.Status, st.Reason = p, "waiting", step.Summary
	return nil
}
