package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"hz/internal/events"
)

type Claude struct{ Bin string }

func (c *Claude) Run(ctx context.Context, sp Spec) (Result, error) {
	if !sp.ReadOnly || sp.Session != "" {
		return Result{}, errors.New("Claude Code workers require a fresh read-only session")
	}
	schema, err := os.ReadFile(sp.Schema)
	if err != nil {
		return Result{}, err
	}
	argv := []string{c.Bin, "-p", "--verbose", "--output-format", "stream-json", "--no-session-persistence",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--disable-slash-commands",
		"--setting-sources", "", "--settings", `{"disableAllHooks":true}`,
		"--permission-mode", "dontAsk", "--tools", "Read,Glob,Grep", "--allowedTools", "Read,Glob,Grep",
		"--add-dir", filepath.Dir(sp.Schema), "--json-schema", string(schema)}
	if sp.Model != "" {
		argv = append(argv, "--model", sp.Model)
	}
	if sp.Reasoning != "" {
		argv = append(argv, "--effort", sp.Reasoning)
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CLAUDECODE=") && !strings.HasPrefix(kv, "CLAUDE_SESSION_ID=") && !strings.HasPrefix(kv, "CLAUDE_CODE_SESSION_ID=") {
			env = append(env, kv)
		}
	}
	state := &claudeState{tools: map[string]string{}}
	_, code, err := execute(ctx, sp, "claude", argv, env, sp.Worktree, sp.Prompt, state)
	if err != nil {
		return Result{}, err
	}
	if code != 0 || !state.done {
		detail := state.failure
		if detail == "" {
			detail = Tail(filepath.Join(sp.Dir, "stderr.log"), 400)
		}
		return Result{}, fmt.Errorf("Claude Code did not complete the review (exit %d): %s", code, detail)
	}
	return Result{OK: true, Session: state.session, Text: state.last}, nil
}

type claudeState struct {
	session, last, failure string
	done                   bool
	tools                  map[string]string
}

func (s *claudeState) Session() string { return s.session }

func (s *claudeState) parse(b []byte, j *events.Journal) {
	var e struct {
		Type, Subtype, Result string
		Session               string          `json:"session_id"`
		Error                 bool            `json:"is_error"`
		Structured            json.RawMessage `json:"structured_output"`
		Usage                 struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
			Cached int `json:"cache_read_input_tokens"`
		}
		Message struct {
			Content []struct {
				Type, Text, Name, ID string
				ToolID               string `json:"tool_use_id"`
				Error                bool   `json:"is_error"`
			}
		}
	}
	if json.Unmarshal(b, &e) != nil {
		j.Add(events.Event{Kind: "error", Message: "could not parse Claude Code event"})
		return
	}
	if e.Session != "" {
		s.session = e.Session
	}
	switch e.Type {
	case "assistant", "user":
		for _, p := range e.Message.Content {
			switch p.Type {
			case "text":
				if e.Type == "assistant" {
					j.Add(events.Event{Kind: "message", Text: p.Text})
				}
			case "tool_use":
				s.tools[p.ID] = p.Name
				j.Add(events.Event{Kind: "tool", ID: p.ID, Tool: toolKind(strings.ToLower(p.Name)), Title: p.Name, Status: "running"})
			case "tool_result":
				name := s.tools[p.ToolID]
				status := "ok"
				if p.Error {
					status = "error"
				}
				j.Add(events.Event{Kind: "tool", ID: p.ToolID, Tool: toolKind(strings.ToLower(name)), Title: name, Status: status})
			}
		}
	case "result":
		j.Add(events.Event{Kind: "usage", Input: e.Usage.Input + e.Usage.Cached, Cached: e.Usage.Cached, Output: e.Usage.Output})
		s.done = e.Subtype == "success" && !e.Error
		if !s.done {
			s.failure = events.Clip(e.Subtype+" "+e.Result, 400)
			j.Add(events.Event{Kind: "error", Message: s.failure})
			return
		}
		s.last = e.Result
		if len(e.Structured) > 0 && string(e.Structured) != "null" {
			s.last = string(e.Structured)
		}
	}
}
