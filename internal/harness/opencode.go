package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"

	"hz/internal/events"
)

// OpenCode — адаптер OpenCode CLI. reviewer идёт через свой агент и личный конфиг hz, docs/10.
type OpenCode struct {
	Bin   string
	State string // каталог состояния hz: сюда пишется конфиг агента
}

func NewOpenCode(state string) (*OpenCode, error) {
	bin := os.Getenv("HZ_OPENCODE")
	if bin == "" {
		var err error
		if bin, err = exec.LookPath("opencode"); err != nil {
			return nil, fmt.Errorf("opencode не найден в PATH")
		}
	}
	return &OpenCode{Bin: bin, State: state}, nil
}

func (o *OpenCode) Run(ctx context.Context, sp Spec) (Result, error) {
	cfg, err := o.reviewerConfig()
	if err != nil {
		return Result{}, err
	}
	argv := []string{o.Bin, "run", "--standalone", "--format", "json", "--archived", "--agent", "hz-reviewer"}
	if sp.Reasoning != "" {
		argv = append(argv, "--variant", sp.Reasoning)
	}
	if sp.Model != "" {
		argv = append(argv, "--model", sp.Model)
	}
	env := append(os.Environ(), "OPENCODE_CONFIG="+cfg, "OPENCODE_DISABLE_CLAUDE_CODE_PROMPT=1")
	st := &ocState{}
	_, code, err := execute(ctx, sp, "opencode", argv, env, sp.Worktree, sp.Prompt, st)
	if err != nil {
		return Result{}, err
	}
	if sp.Session != "" && st.session != sp.Session {
		return Result{Session: st.session}, fmt.Errorf("сессия не совпала: ожидалась %s, ответила %s", sp.Session, st.session)
	}
	res := Result{OK: st.done, Text: st.last, Session: st.session}
	if code != 0 && !st.done {
		return res, fmt.Errorf("opencode завершился с кодом %d: %s", code, Tail(filepath.Join(sp.Dir, "stderr.log"), 400))
	}
	return res, nil
}

func (o *OpenCode) Interactive(sp Spec) (string, error) {
	return "", errors.New("writer может быть только Codex: у других харнесов нет сессии, которую продолжить без терминала")
}

func (o *OpenCode) FindSession(worktree string) (string, error) {
	return "", errors.New("у OpenCode hz не ищет сессии")
}

// reviewerConfig пишет конфиг агента hz-reviewer: всё запрещено, кроме чтения; MCP-серверы выключены.
func (o *OpenCode) reviewerConfig() (string, error) {
	out, err := exec.Command(o.Bin, "debug", "config").Output()
	if err != nil {
		return "", fmt.Errorf("не удалось прочитать конфигурацию OpenCode: %w", err)
	}
	servers, err := mcpServers(out)
	if err != nil {
		return "", fmt.Errorf("вывод opencode debug config не разобрался: %w", err)
	}
	path := filepath.Join(o.State, "opencode", "reviewer.json")
	b := reviewerConfig(servers)
	if old, _ := os.ReadFile(path); string(old) != string(b) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			return "", err
		}
	}
	return path, nil
}

// mcpServers достаёт имена MCP-серверов из вывода opencode debug config.
func mcpServers(debugConfig []byte) ([]string, error) {
	var srcs []struct {
		Info struct {
			MCP struct {
				Servers map[string]json.RawMessage `json:"servers"`
			} `json:"mcp"`
		} `json:"info"`
	}
	if err := json.Unmarshal(debugConfig, &srcs); err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, s := range srcs {
		for name := range s.Info.MCP.Servers {
			set[name] = true
		}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func reviewerConfig(servers []string) []byte {
	off := map[string]map[string]bool{}
	for _, s := range servers {
		off[s] = map[string]bool{"enabled": false}
	}
	cfg := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"agent": map[string]any{
			"hz-reviewer": map[string]any{
				"mode":        "primary",
				"description": "reviewer hz: только читает файлы",
				"prompt":      "Ты reviewer кода. Ты только читаешь файлы и отвечаешь текстом. Ничего не изменяй и не запускай команды.",
				"permissions": []map[string]string{
					{"action": "*", "resource": "*", "effect": "deny"},
					{"action": "read", "resource": "*", "effect": "allow"},
					{"action": "glob", "resource": "*", "effect": "allow"},
					{"action": "grep", "resource": "*", "effect": "allow"},
				},
			},
		},
		"mcp": map[string]any{"servers": off},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return append(b, '\n')
}

type ocState struct {
	session, last string
	done, began   bool
}

func (s *ocState) Session() string { return s.session }

func (s *ocState) parse(b []byte, j *events.Journal) {
	var e struct {
		Type      string `json:"type"`
		SessionID string `json:"sessionID"`
		Error     *struct {
			Message string
		} `json:"error"`
		Part *struct {
			Type, Tool, Text, Reason string
			PartID                   string `json:"partID"`
			State                    *struct {
				Status string
				Input  map[string]any
				Output string
				Time   struct{ Start, End int64 } `json:"time"`
			} `json:"state"`
			Tokens *struct {
				Input, Output int
				Cache         struct{ Read int } `json:"cache"`
			} `json:"tokens"`
		} `json:"part"`
	}
	if json.Unmarshal(b, &e) != nil {
		j.Add(events.Event{Kind: "error", Message: "строка потока не разобралась"})
		return
	}
	if !s.began && e.SessionID != "" {
		s.began, s.session = true, e.SessionID // отдельного события «сессия создана» в потоке нет
	}
	switch e.Type {
	case "text":
		if e.Part != nil {
			s.last = e.Part.Text
			j.Add(events.Event{Kind: "message", Text: e.Part.Text})
		}
	case "tool_use":
		if e.Part == nil || e.Part.State == nil {
			return
		}
		p := e.Part
		ev := events.Event{Kind: "tool", ID: p.PartID, Tool: toolKind(p.Tool), Status: "ok", Detail: events.Clip(p.State.Output, 2000)}
		ev.Ms = (p.State.Time.End - p.State.Time.Start)
		if v, ok := p.State.Input["path"].(string); ok {
			ev.Title = p.Tool + " · " + v
		} else if v, ok := p.State.Input["pattern"].(string); ok {
			ev.Title = p.Tool + " · " + v
		} else {
			ev.Title = p.Tool
		}
		j.Add(ev)
	case "step_finish":
		if e.Part == nil {
			return
		}
		if e.Part.Tokens != nil {
			j.Add(events.Event{Kind: "usage", Input: e.Part.Tokens.Input, Output: e.Part.Tokens.Output, Cached: e.Part.Tokens.Cache.Read})
		}
		if e.Part.Reason == "stop" {
			s.done = true
		}
	case "error":
		msg := "харнес сообщил об ошибке"
		if e.Error != nil && e.Error.Message != "" {
			msg = e.Error.Message
		}
		j.Add(events.Event{Kind: "error", Message: msg})
	}
}

func toolKind(tool string) string {
	switch tool {
	case "read":
		return "read"
	case "glob", "grep":
		return "search"
	case "shell":
		return "shell"
	case "webfetch", "websearch":
		return "web"
	}
	return "other"
}
