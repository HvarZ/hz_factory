package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"hz/internal/events"
)

// Codex — адаптер Codex CLI. Факты о флагах — docs/08, 09, 10.
type Codex struct {
	Bin  string
	Home string // CODEX_HOME, по умолчанию ~/.codex
}

func NewCodex() (*Codex, error) {
	bin := os.Getenv("HZ_CODEX")
	if bin == "" {
		var err error
		if bin, err = exec.LookPath("codex"); err != nil {
			return nil, fmt.Errorf("codex не найден в PATH")
		}
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, _ := os.UserHomeDir()
		home = filepath.Join(user, ".codex")
	}
	return &Codex{Bin: bin, Home: home}, nil
}

func (c *Codex) Run(ctx context.Context, sp Spec) (Result, error) {
	argv := []string{c.Bin, "exec"}
	if sp.Session != "" {
		argv = append(argv, "resume") // у resume нет флага песочницы: writer работает с политикой пользователя
	}
	argv = append(argv, "--json")
	if sp.Session == "" {
		argv = append(argv, "--ephemeral", "-C", sp.Worktree)
		if sp.ReadOnly {
			argv = append(argv, "-s", "read-only", "-c", `approval_policy="never"`)
		} else {
			argv = append(argv, "-s", "workspace-write")
		}
	}
	if sp.Isolated {
		args, err := c.isolation()
		if err != nil {
			return Result{}, err
		}
		argv = append(argv, args...)
	}
	if sp.Reasoning != "" {
		argv = append(argv, "-c", "model_reasoning_effort="+strconv.Quote(sp.Reasoning))
	}
	if sp.Model != "" {
		argv = append(argv, "-m", sp.Model)
	}
	raw := filepath.Join(sp.Dir, "codex-last.txt")
	if sp.Schema != "" {
		if err := os.Remove(raw); err != nil && !os.IsNotExist(err) {
			return Result{}, err
		}
		argv = append(argv, "--output-schema", sp.Schema, "-o", raw)
	}
	if sp.Session != "" {
		argv = append(argv, sp.Session)
	}
	argv = append(argv, "-") // промпт из stdin

	st := &codexState{started: map[string]time.Time{}}
	_, code, err := execute(ctx, sp, "codex", argv, os.Environ(), sp.Worktree, sp.Prompt, st)
	if err != nil {
		return Result{}, err
	}
	if sp.Session != "" && st.session != sp.Session {
		return Result{Session: st.session}, fmt.Errorf("сессия не совпала: ожидалась %s, ответила %s", sp.Session, st.session)
	}
	res := Result{OK: st.done, Text: st.last, Session: st.session}
	if sp.Schema != "" {
		if b, err := os.ReadFile(raw); err == nil && strings.TrimSpace(string(b)) != "" {
			res.Text = string(b)
		}
	}
	if code != 0 && !st.done {
		return res, fmt.Errorf("codex завершился с кодом %d: %s", code, Tail(filepath.Join(sp.Dir, "stderr.log"), 400))
	}
	return res, nil
}

func (c *Codex) Interactive(sp Spec) (string, error) {
	argv := []string{c.Bin}
	if sp.Session != "" {
		argv = append(argv, "resume")
	}
	argv = append(argv, "-C", sp.Worktree)
	if sp.Session != "" {
		argv = append(argv, sp.Session)
	}
	if sp.Prompt != "" {
		argv = append(argv, sp.Prompt)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = sp.Worktree
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return "", cmd.Run()
}

// FindSession берёт самую свежую сессию, чей cwd равен worktree.
func (c *Codex) FindSession(worktree string) (string, error) {
	want, _ := filepath.EvalSymlinks(worktree)
	var best string
	var at time.Time
	root := filepath.Join(c.Home, "sessions")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "rollout-") || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		line, _ := bufio.NewReader(io.LimitReader(f, 16<<10)).ReadBytes('\n')
		f.Close()
		var m struct {
			Payload struct{ ID, Cwd string } `json:"payload"`
		}
		if json.Unmarshal(line, &m) != nil || m.Payload.ID == "" {
			return nil
		}
		if got, _ := filepath.EvalSymlinks(m.Payload.Cwd); got != want {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().After(at) {
			at, best = info.ModTime(), m.Payload.ID
		}
		return nil
	})
	if best == "" {
		return "", fmt.Errorf("сессия Codex в %s не найдена", worktree)
	}
	return best, err
}

// isolation выключает для одного запуска MCP, скиллы, плагины и хуки, не трогая конфиг.
func (c *Codex) isolation() ([]string, error) {
	out, err := exec.Command(c.Bin, "mcp", "list", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("не удалось перечислить MCP-серверы Codex: %w", err)
	}
	var servers []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(out, &servers); err != nil {
		return nil, fmt.Errorf("вывод codex mcp list не разобрался: %w", err)
	}
	names := make([]string, len(servers))
	for i, s := range servers {
		names[i] = s.Name
	}
	user, _ := os.UserHomeDir()
	return isolationArgs(names, skillFiles(filepath.Join(user, ".agents", "skills"), filepath.Join(c.Home, "skills"))), nil
}

func skillFiles(roots ...string) []string {
	var out []string
	for _, root := range roots {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && d.Name() == "SKILL.md" {
				out = append(out, p)
			}
			return nil
		})
	}
	sort.Strings(out)
	return out
}

func isolationArgs(servers, skills []string) []string {
	parts := make([]string, len(servers))
	for i, s := range servers {
		parts[i] = fmt.Sprintf("%q={enabled=false}", s) // кавычки в точечной записи не работают, работает общая таблица
	}
	var args []string
	if len(servers) > 0 {
		args = append(args, "-c", "mcp_servers={"+strings.Join(parts, ",")+"}")
	}
	if len(skills) > 0 {
		items := make([]string, len(skills))
		for i, p := range skills {
			items[i] = fmt.Sprintf("{path=%q,enabled=false}", p) // нужен путь к файлу SKILL.md, каталог не работает
		}
		args = append(args, "-c", "skills.config=["+strings.Join(items, ",")+"]")
	}
	return append(args, "--disable", "plugins", "--disable", "apps", "--disable", "hooks")
}

type codexState struct {
	session, last string
	done          bool
	started       map[string]time.Time
}

func (s *codexState) Session() string { return s.session }

func (s *codexState) parse(b []byte, j *events.Journal) {
	var e struct {
		Type     string `json:"type"`
		ThreadID string `json:"thread_id"`
		Item     *struct {
			ID               string `json:"id"`
			Type             string `json:"type"`
			Text             string `json:"text"`
			Command          string `json:"command"`
			AggregatedOutput string `json:"aggregated_output"`
			Status           string `json:"status"`
			ExitCode         *int   `json:"exit_code"`
		} `json:"item"`
		Usage *struct {
			InputTokens       int `json:"input_tokens"`
			CachedInputTokens int `json:"cached_input_tokens"`
			OutputTokens      int `json:"output_tokens"`
		} `json:"usage"`
		Error *struct{ Message string } `json:"error"`
	}
	if json.Unmarshal(b, &e) != nil {
		j.Add(events.Event{Kind: "error", Message: "строка потока не разобралась"})
		return
	}
	switch e.Type {
	case "thread.started":
		s.session = e.ThreadID
	case "item.started":
		if e.Item != nil && e.Item.Type == "command_execution" {
			s.started[e.Item.ID] = time.Now()
			j.Add(events.Event{Kind: "tool", ID: e.Item.ID, Tool: "shell", Status: "running", Title: events.Clip(e.Item.Command, 200)})
		}
	case "item.completed":
		if e.Item == nil {
			return
		}
		switch e.Item.Type {
		case "agent_message":
			s.last = e.Item.Text
			j.Add(events.Event{Kind: "message", Text: e.Item.Text})
		case "command_execution":
			ev := events.Event{Kind: "tool", ID: e.Item.ID, Tool: "shell", Title: events.Clip(e.Item.Command, 200), Detail: events.Clip(e.Item.AggregatedOutput, 2000)}
			ev.Status = "ok"
			if e.Item.ExitCode != nil && *e.Item.ExitCode != 0 {
				ev.Status = "error"
			}
			if t, ok := s.started[e.Item.ID]; ok {
				ev.Ms = time.Since(t).Milliseconds()
			}
			j.Add(ev)
		}
	case "turn.completed":
		s.done = true
		if e.Usage != nil {
			j.Add(events.Event{Kind: "usage", Input: e.Usage.InputTokens, Output: e.Usage.OutputTokens, Cached: e.Usage.CachedInputTokens})
		}
	case "turn.failed", "error":
		msg := "харнес сообщил об ошибке"
		if e.Error != nil && e.Error.Message != "" {
			msg = e.Error.Message
		}
		j.Add(events.Event{Kind: "error", Message: msg})
	}
}
