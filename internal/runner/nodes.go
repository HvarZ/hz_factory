package runner

import (
	"context"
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
		return nil, nil, errors.New("нет output — схемы финального сообщения")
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
func (r *Runner) shell(ctx context.Context, n *graph.Node, step *store.Step) string {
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
		return failStep(step, err.Error())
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
	store.WriteJSON(r.run.Path(step.Dir, "output.json"), gateOut{Pass: pass, Items: items, Log: "gate.log"})
	if pass {
		step.Summary = "всё зелёное" // длительность строка шага добавит сама
		return "pass"
	}
	step.Summary = "упало: " + strings.Join(failed, ", ")
	r.out("  ▸ %s: %s · лог %s", step.Node, step.Summary, r.run.Path(step.Dir, "gate.log"))
	return "fail"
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
	st := r.st()
	hr := r.d.Harness[n.Harness]
	if hr == nil {
		return stepError(step, fmt.Sprintf("нет адаптера для харнеса %q", n.Harness))
	}
	sch, schemaText, err := r.schema(n)
	if err != nil {
		return stepError(step, err.Error())
	}
	writer := isWriter(n)
	var extra string
	for attempt := 1; attempt <= 2; attempt++ {
		step.Attempt = attempt
		sp, outside, err := r.prepare(n, step, schemaText, extra)
		if err != nil {
			return stepError(step, err.Error())
		}
		before, _ := git.Status(st.Worktree)
		res, err := hr.Run(ctx, sp)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			err = r.check(step, sch, res, outside, writer)
		}
		if !writer {
			if after, _ := git.Status(st.Worktree); after != before {
				git.Reset(st.Worktree)
				step.Note = "ревьюер менял worktree — изменения откатены"
				r.out("  ▸ %s менял файлы в worktree — откатено", step.Node)
			}
		}
		if err == nil {
			step.Status, step.Result = "ok", "ok"
			return nil
		}
		r.out("  ▸ %s: попытка %d не принята: %s", step.Node, attempt, events.Clip(err.Error(), 200))
		extra = fmt.Sprintf("Предыдущий ответ не принят:\n%v\nИсправь это и ответь снова — только JSON по схеме.", err)
	}
	return stepError(step, "две попытки не приняты")
}

// check применяет к ответу агента схему и правила контракта.
func (r *Runner) check(step *store.Step, sch *jsonschema.Schema, res harness.Result, outside []string, writer bool) error {
	out := r.run.Path(step.Dir, "output.json")
	if writer {
		var rep contract.Report
		if err := contract.Parse(sch, res.Text, &rep); err != nil {
			return err
		}
		if status, _ := git.Status(r.st().Worktree); status == "" {
			return errors.New("ход закончился без изменений в worktree")
		}
		step.Summary = reportSummary(rep)
		os.WriteFile(out, []byte(res.Text), 0o644)
		return nil
	}
	var v contract.Verdict
	if err := contract.Parse(sch, res.Text, &v); err != nil {
		return err
	}
	if gap := v.UnaskedGap(); gap > 0 {
		return fmt.Errorf("%d изменений с основанием none, а замечаний unasked не хватает на %d", gap, gap)
	}
	if len(outside) > 0 && !coversUnasked(v, outside) {
		return fmt.Errorf("файлы за границами пакета задачи без замечания unasked: %s", strings.Join(outside, ", "))
	}
	step.Summary = verdictSummary(v)
	os.WriteFile(out, []byte(res.Text), 0o644)
	return nil
}
