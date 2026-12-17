package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"
	"time"

	"hz/internal/git"
	"hz/internal/graph"
	"hz/internal/harness"
	"hz/internal/store"
)

// prepare складывает входы шага в каталог in/ и собирает запуск.
// Возвращает запуск и файлы, изменённые за границами пакета задачи.
func (r *Runner) prepare(n *graph.Node, step *store.Step, schemaText []byte, extra, wt string) (harness.Spec, []string, error) {
	st := r.st()
	dir := r.run.Path(step.Dir)
	in := filepath.Join(dir, "in")
	if err := os.RemoveAll(in); err != nil {
		return harness.Spec{}, nil, err
	}
	if err := os.MkdirAll(in, 0o755); err != nil {
		return harness.Spec{}, nil, err
	}
	files := map[string]string{}
	put := func(name, fname string, b []byte) error {
		if err := os.WriteFile(filepath.Join(in, fname), b, 0o644); err != nil {
			return err
		}
		files[name] = filepath.Join(in, fname)
		return nil
	}
	putJSON := func(name, fname string, v any) error {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		return put(name, fname, b)
	}
	if err := put("schema", "schema.json", schemaText); err != nil {
		return harness.Spec{}, nil, err
	}
	if err := put("task", "task.md", []byte(taskText(st.Packet))); err != nil {
		return harness.Spec{}, nil, err
	}

	outside := []string{}
	if isWriter(n) {
		if st.SessionID == "" {
			return harness.Spec{}, nil, errors.New("нет сессии writer: автономному ходу нечего продолжать")
		}
		revs := map[string]json.RawMessage{}
		for _, rev := range r.reviewers() {
			if s, ok := r.run.LastDone(rev); ok {
				var v json.RawMessage
				if err := r.readOutput(s, &v); err != nil {
					return harness.Spec{}, nil, err
				}
				revs[rev] = v
			}
		}
		for _, f := range []struct {
			name, fname string
			v           any
		}{
			{"reviews", "reviews.json", revs},
			{"blocking", "blocking.json", r.led.blocking(severities(r.g.Nodes[r.triageNode()]))},
			{"ledger", "ledger.json", r.led},
		} {
			if err := putJSON(f.name, f.fname, f.v); err != nil {
				return harness.Spec{}, nil, err
			}
		}
		if st.Answer != "" {
			if err := put("answer", "answer.md", []byte(st.Answer)); err != nil {
				return harness.Spec{}, nil, err
			}
		}
		if g, ok := r.run.Last("gate"); ok && g.Status == "fail" {
			files["gate_log"] = r.run.Path(g.Dir, "gate.log")
		}
		head, err := git.HEAD(st.Worktree)
		if err != nil {
			return harness.Spec{}, nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "head"), []byte(head), 0644); err != nil {
			return harness.Spec{}, nil, err
		}
	} else {
		full, err := git.Diff(wt, st.DiffBase())
		if err != nil {
			return harness.Spec{}, nil, err
		}
		delta := full
		if from, ok := r.deltaBase(); ok {
			if d, err := git.Delta(wt, from); err == nil {
				delta = d
			}
		}
		for _, f := range []struct {
			name, fname string
			b           []byte
		}{
			{"diff", "diff.patch", full},
			{"delta", "delta.patch", delta},
		} {
			if err := put(f.name, f.fname, f.b); err != nil {
				return harness.Spec{}, nil, err
			}
		}
		if err := putJSON("ledger", "ledger.json", r.led.byReviewer(step.Node)); err != nil {
			return harness.Spec{}, nil, err
		}
		if changed, err := git.ChangedFiles(wt, st.DiffBase()); err != nil {
			return harness.Spec{}, nil, err
		} else {
			// файл за границами требует замечания, пока на него никто не пожаловался
			for _, f := range OutOfScope(changed, st.Packet.Scope) {
				if !r.led.hasUnasked(f) {
					outside = append(outside, f)
				}
			}
		}
	}

	prompt, err := r.prompt(n, step, files, schemaText, extra, wt)
	if err != nil {
		return harness.Spec{}, nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "prompt.md"), []byte(prompt), 0o644); err != nil {
		return harness.Spec{}, nil, err
	}
	sp := harness.Spec{Dir: dir, Node: step.Node, Round: st.Round, Worktree: wt, Prompt: prompt, Model: n.Model, Reasoning: n.Reasoning,
		ReadOnly: n.Permissions != "workspace-write", Isolated: n.MCP == "none" || n.Skills == "none",
		Schema: files["schema"], Timeout: r.timeout(n, 30*time.Minute), Live: r.d.Live}
	if isWriter(n) {
		sp.Session = st.SessionID
	}
	return sp, outside, nil
}

// deltaBase — коммит, с которого считают изменения круга: HEAD перед последним ходом writer.
func (r *Runner) deltaBase() (string, bool) {
	for i := len(r.st().Steps) - 1; i >= 0; i-- {
		s := r.st().Steps[i]
		if (s.Mode == "headless" || s.Mode == "external") && s.Done() && isWriter(r.g.Nodes[s.Node]) {
			if b, err := os.ReadFile(r.run.Path(s.Dir, "head")); err == nil {
				return strings.TrimSpace(string(b)), true
			}
		}
	}
	return "", false
}

// prompt собирает текст скилла, промпт шага с переменными и поправку после неудачной попытки.
func (r *Runner) prompt(n *graph.Node, step *store.Step, files map[string]string, schemaText []byte, extra, wt string) (string, error) {
	st := r.st()
	var b strings.Builder
	skill, err := r.asset(n.Skill)
	if err != nil {
		return "", err
	}
	if len(skill) > 0 {
		b.WriteString(stripFrontMatter(skill))
		b.WriteString("\n\n")
	}
	tpl, err := r.asset(n.Prompt)
	if err != nil {
		return "", err
	}
	body := ""
	if slices.Contains(graph.WorkerPrompts, n.Prompt) {
		body = strings.TrimSpace(string(tpl))
		if n.PromptText != nil {
			body = *n.PromptText
		}
		tpl, err = r.asset(graph.WorkerContext)
		if err != nil {
			return "", err
		}
	}
	t, err := template.New("step").Parse(string(tpl))
	if err != nil {
		return "", err
	}
	data := map[string]any{"round": st.Round, "attempt": step.Attempt, "task": st.Title, "repo": st.Repo, "base": st.Base,
		"branch": st.Branch, "worktree": wt, "files": files, "schema": string(schemaText)}
	if err := t.Execute(&b, data); err != nil {
		return "", err
	}
	for _, part := range []string{body, n.Instructions, extra} {
		if part != "" {
			b.WriteString("\n\n")
			b.WriteString(part)
		}
	}
	return b.String(), nil
}

func stripFrontMatter(b []byte) string {
	s := strings.TrimSpace(string(b))
	if strings.HasPrefix(s, "---") {
		if i := strings.Index(s[3:], "\n---"); i >= 0 {
			return strings.TrimSpace(s[3+i+4:])
		}
	}
	return s
}

// taskText — пакет задачи текстом: задача, критерии, доказательства, границы.
func taskText(p store.Packet) string {
	var b strings.Builder
	b.WriteString(p.Task)
	list := func(title string, xs []string) {
		if len(xs) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n\n%s:\n", title)
		for _, x := range xs {
			fmt.Fprintf(&b, "- %s\n", x)
		}
	}
	list("Что считать готовым", p.Criteria)
	list("Чем доказать (каждую строку запускает гейт)", p.Proofs)
	list("Какие файлы менять", p.Scope)
	return b.String()
}

// openingMessage — первое сообщение writer в терминале: пакет задачи и правила работы в worktree.
func openingMessage(st *store.State) string {
	return "Работаем над задачей в ветке `" + st.Branch + "`. Это worktree фабрики hz: правь файлы без коммита и push. Коммит создаст hz.\n\n" +
		taskText(st.Packet) + "\n\nКогда закончишь — просто выйди из сессии: hz запустит проверки и спросит про ревью."
}
