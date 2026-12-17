package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"hz/internal/contract"
	"hz/internal/events"
	"hz/internal/git"
	"hz/internal/graph"
	"hz/internal/harness"
	"hz/internal/store"
)

func (r *Runner) timeout(n *graph.Node, def time.Duration) time.Duration {
	if n.Timeout == "" {
		return def
	}
	if d, err := time.ParseDuration(n.Timeout); err == nil {
		return d
	}
	return def
}

func (r *Runner) asset(name string) ([]byte, error) {
	if name == "" {
		return nil, nil
	}
	return fs.ReadFile(r.d.Assets, name)
}

// schema компилирует схему финального сообщения узла; её текст уходит в промпт.
func (r *Runner) schema(n *graph.Node) (*jsonschema.Schema, []byte, error) {
	b, err := r.asset(n.Output)
	if err != nil {
		return nil, nil, err
	}
	if len(b) == 0 {
		return nil, nil, errors.New("missing final response schema in output")
	}
	s, err := contract.Compile(b)
	return s, b, err
}

type shellItem struct {
	Name string `json:"name"` // gate или строка доказательства целиком
	Cmd  string `json:"cmd"`
	OK   bool   `json:"ok"`
	MS   int64  `json:"ms"`
}

type gateOut struct {
	Pass  bool        `json:"pass"`
	Items []shellItem `json:"items"`
	Log   string      `json:"log"`
}

// shell запускает в worktree команды узла: гейт — команду проекта и доказательства, command — свою команду.
func (r *Runner) shell(ctx context.Context, n *graph.Node, step *store.Step) (string, error) {
	st := r.st()
	items := []shellItem{}
	if n.Kind == "command" {
		items = append(items, shellItem{Name: step.Node, Cmd: n.Run})
	} else {
		if cmd := strings.TrimSpace(r.d.Gate); cmd != "" {
			items = append(items, shellItem{Name: "gate", Cmd: cmd})
		}
		for _, p := range st.Packet.Proofs {
			line := strings.TrimSpace(p)
			cmd := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "cmd:"), "test:"))
			items = append(items, shellItem{Name: line, Cmd: cmd})
		}
	}
	f, err := os.Create(r.run.Path(step.Dir, "gate.log"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	pass, failed := true, []string{}
	for i := range items {
		it := &items[i]
		fmt.Fprintf(f, "\n$ %s\n", it.Cmd)
		started := time.Now()
		cmd := exec.CommandContext(ctx, "sh", "-c", it.Cmd)
		cmd.Dir, cmd.Stdout, cmd.Stderr = st.Worktree, f, f
		it.OK = cmd.Run() == nil && ctx.Err() == nil
		it.MS = time.Since(started).Milliseconds()
		if !it.OK {
			pass = false
			failed = append(failed, it.Name)
		}
	}
	if err := store.WriteJSON(r.run.Path(step.Dir, "output.json"), gateOut{Pass: pass, Items: items, Log: "gate.log"}); err != nil {
		return "", err
	}
	if pass {
		step.Summary = "checks passed" // длительность строка шага добавит сама
		return "pass", nil
	}
	step.Summary = "failed: " + strings.Join(failed, ", ")
	r.out("  ▸ %s: %s · log %s", step.Node, step.Summary, r.run.Path(step.Dir, "gate.log"))
	return "fail", nil
}

func failStep(step *store.Step, msg string) string {
	step.Status, step.Result, step.Summary = "error", "error", msg
	step.Ended = time.Now()
	return "error"
}

func stepError(step *store.Step, msg string) error {
	failStep(step, msg)
	return nil // шаг упал: обход продолжится и спросит человека
}

// headless запускает харнес без человека: две попытки, вторая — с текстом ошибки первой.
func (r *Runner) headless(ctx context.Context, n *graph.Node, step *store.Step) error {
	hr := r.d.Harness[n.Harness]
	if hr == nil {
		return stepError(step, fmt.Sprintf("no adapter for harness %q", n.Harness))
	}
	sch, schemaText, err := r.schema(n)
	if err != nil {
		return stepError(step, err.Error())
	}
	var extra string
	for attempt := 1; attempt <= 2; attempt++ {
		step.Attempt = attempt
		payload, err := r.attempt(ctx, n, step, hr, sch, schemaText, extra)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			// Запись результата не должна повторно запускать writer при ошибке диска.
			if err := store.WriteJSON(r.run.Path(step.Dir, "output.json"), payload); err != nil {
				return err
			}
			step.Status, step.Result = "ok", "ok"
			return nil
		}
		r.out("  ▸ %s: attempt %d rejected: %s", step.Node, attempt, events.Clip(err.Error(), 200))
		extra = fmt.Sprintf("Previous response rejected:\n%v\nCorrect the response. Return only JSON that matches the schema.", err)
	}
	return stepError(step, "both attempts rejected")
}

// attempt изолирует каждую попытку reviewer, включая повтор после ошибки.
func (r *Runner) attempt(ctx context.Context, n *graph.Node, step *store.Step, hr harness.Runner, sch *jsonschema.Schema, schemaText []byte, extra string) (payload json.RawMessage, err error) {
	wt := r.st().Worktree
	writer := isWriter(n)
	if !writer {
		var cleanup func() error
		wt, cleanup, err = git.ReviewCopy(wt, step.ReviewSHA)
		if err != nil {
			return nil, err
		}
		defer func() { err = errors.Join(err, cleanup()) }()
	}
	sp, outside, err := r.prepare(n, step, schemaText, extra, wt)
	if err != nil {
		return nil, err
	}
	res, err := hr.Run(ctx, sp)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if !writer {
		status, err := git.Status(wt)
		if err != nil {
			return nil, err
		}
		head, err := git.HEAD(wt)
		if err != nil {
			return nil, err
		}
		if status != "" || head != step.ReviewSHA {
			step.Note = "reviewer modified the temporary worktree"
			return nil, errors.New(step.Note)
		}
	}
	if err := r.check(step, sch, res, outside, writer); err != nil {
		return nil, err
	}
	// RawMessage сохраняет null в необязательных полях строгой схемы.
	return json.RawMessage(contract.Unfence(res.Text)), nil
}

// readOutput проверяет и старые ответы, сохранённые с Markdown-разметкой.
func (r *Runner) readOutput(s store.Step, v any) error {
	path := r.run.Path(s.Dir, "output.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sch, _, err := r.schema(r.g.Nodes[s.Node])
	if err != nil {
		return err
	}
	if err := contract.Parse(sch, string(raw), v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// check применяет к ответу агента схему и правила контракта.
func (r *Runner) check(step *store.Step, sch *jsonschema.Schema, res harness.Result, outside []string, writer bool) error {
	if writer {
		var rep contract.Report
		if err := contract.Parse(sch, res.Text, &rep); err != nil {
			return err
		}
		if status, err := git.Status(r.st().Worktree); err != nil {
			return err
		} else if status == "" {
			return errors.New("turn ended without changes to the worktree")
		}
		step.Summary = reportSummary(rep)
		return nil
	}
	var v contract.Verdict
	if err := contract.Parse(sch, res.Text, &v); err != nil {
		return err
	}
	if gap := v.UnaskedGap(); gap > 0 {
		return fmt.Errorf("%d changes with reason none, missing %d unasked findings", gap, gap)
	}
	if len(outside) > 0 && !coversUnasked(v, outside) {
		return fmt.Errorf("files outside task scope without an unasked finding: %s", strings.Join(outside, ", "))
	}
	step.Summary = verdictSummary(v)
	return nil
}
