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
	"strings"

	"hz/internal/events"
)

// OpenCode — адаптер OpenCode CLI. reviewer идёт через свой агент и личный конфиг hz, docs/10.
type OpenCode struct {
	Bin string
}

func (o *OpenCode) Run(ctx context.Context, sp Spec) (Result, error) {
	if !sp.ReadOnly || sp.Session != "" {
		return Result{}, errors.New("OpenCode workers require a fresh read-only session")
	}
	cfg, err := o.reviewerConfig(ctx, sp)
	if err != nil {
		return Result{}, err
	}
	argv := []string{o.Bin, "run", "--standalone", "--format", "json", "--archived", "--agent", "hz-reviewer"}
	model := sp.Model
	if sp.Reasoning != "" {
		if model == "" || strings.Contains(model, "#") {
			return Result{}, errors.New("OpenCode effort requires a provider/model without a variant")
		}
		model += "#" + sp.Reasoning
	}
	if model != "" {
		argv = append(argv, "--model", model)
	}
	env := append(os.Environ(), "OPENCODE_CONFIG="+cfg, "OPENCODE_DISABLE_CLAUDE_CODE_PROMPT=1")
	st := &ocState{}
	_, code, err := execute(ctx, sp, "opencode", argv, env, sp.Worktree, sp.Prompt, st)
	if err != nil {
		return Result{}, err
	}
	res := Result{OK: st.done, Text: st.last, Session: st.session}
	if code != 0 || !st.done || st.failed {
		return res, fmt.Errorf("opencode exited with code %d: %s", code, Tail(filepath.Join(sp.Dir, "stderr.log"), 400))
	}
	return res, nil
}

// reviewerConfig пишет конфиг агента hz-reviewer: всё запрещено, кроме чтения; MCP-серверы выключены.
func (o *OpenCode) reviewerConfig(ctx context.Context, sp Spec) (string, error) {
	cmd := exec.CommandContext(ctx, o.Bin, "debug", "config", "--standalone")
	cmd.Dir = sp.Worktree
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("could not read OpenCode configuration: %w", err)
	}
	servers, err := mcpServers(out)
	if err != nil {
		return "", fmt.Errorf("could not parse opencode debug config output: %w", err)
	}
	path := filepath.Join(sp.Dir, "reviewer.json")
	b := reviewerConfig(servers)
	return path, os.WriteFile(path, b, 0600)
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
				"description": "hz reviewer with read-only access",
				"prompt":      "You are a code reviewer. Read files and respond with text only. Do not change anything or run commands.",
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
	session, last       string
	done, began, failed bool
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
		j.Add(events.Event{Kind: "error", Message: "could not parse stream event"})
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
		s.failed = true
		msg := "harness reported an error"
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
