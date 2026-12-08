package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hz/internal/events"
)

func play(t *testing.T, dir string, st stream, lines ...string) []events.Event {
	t.Helper()
	j, err := events.New(dir, "review.codex", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		st.parse([]byte(l), j)
	}
	j.Close()
	return readEvents(t, filepath.Join(dir, "events.jsonl"))
}

func readEvents(t *testing.T, path string) []events.Event {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []events.Event
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e events.Event
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

func TestParseCodex(t *testing.T) {
	st := &codexState{started: map[string]time.Time{}}
	evs := play(t, t.TempDir(), st,
		`{"type":"thread.started","thread_id":"00000001-0000-7000-8000-000000000001"}`,
		`{"type":"turn.started"}`,
		`{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"Проверю файл."}}`,
		`{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"/bin/zsh -lc \"head -n 1 a.txt\"","aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"/bin/zsh -lc \"head -n 1 a.txt\"","aggregated_output":"alpha\n","exit_code":0,"status":"completed"}}`,
		`{"type":"item.completed","item":{"id":"item_2","type":"command_execution","command":"touch x.txt","aggregated_output":"touch: x.txt: Operation not permitted","exit_code":1,"status":"failed"}}`,
		`{"type":"item.completed","item":{"id":"item_3","type":"agent_message","text":"alpha"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":32247,"cached_input_tokens":27264,"output_tokens":47}}`,
	)
	if st.Session() != "00000001-0000-7000-8000-000000000001" || st.last != "alpha" || !st.done {
		t.Fatalf("итог потока: %+v", st)
	}
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, e.Kind+":"+e.Status)
	}
	want := "message: tool:running tool:ok tool:error message: usage:"
	if strings.Join(kinds, " ") != want {
		t.Fatalf("события %q, ожидались %q", strings.Join(kinds, " "), want)
	}
	if evs[2].Detail != "alpha" || evs[3].Detail != "touch: x.txt: Operation not permitted" || evs[0].Seq != 1 || evs[3].Round != 1 || evs[3].Node != "review.codex" {
		t.Fatalf("поля событий: %+v", evs)
	}
}

func TestParseCodexUnknownAndBroken(t *testing.T) {
	st := &codexState{started: map[string]time.Time{}}
	evs := play(t, t.TempDir(), st,
		`{"type":"something.new","x":1}`,
		`не json`,
		`{"type":"turn.failed","error":{"message":"отказ модели"}}`,
	)
	if len(evs) != 2 || evs[0].Kind != "error" || evs[1].Message != "отказ модели" {
		t.Fatalf("неизвестное событие пропускается, неразборное даёт error: %+v", evs)
	}
}

func TestParseOpenCode(t *testing.T) {
	st := &ocState{}
	evs := play(t, t.TempDir(), st,
		`{"type":"step_start","timestamp":1796729062215,"sessionID":"ses_example000000000000000002","part":{"id":"prt_1","type":"step-start"}}`,
		`{"type":"tool_use","sessionID":"ses_example000000000000000002","part":{"partID":"prt_2","type":"tool","tool":"read","state":{"status":"completed","input":{"path":"a.txt"},"output":"Read file a.txt","time":{"start":1000,"end":1250}}}}`,
		`{"type":"text","sessionID":"ses_example000000000000000002","part":{"type":"text","text":"Первая строка прочитана","time":{"start":1,"end":2}}}`,
		`{"type":"step_finish","sessionID":"ses_example000000000000000002","part":{"type":"step-finish","reason":"tool-calls","tokens":{"input":8981,"output":44,"cache":{"read":0,"write":0}}}}`,
		`{"type":"text","sessionID":"ses_example000000000000000002","part":{"type":"text","text":"Три"}}`,
		`{"type":"step_finish","sessionID":"ses_example000000000000000002","part":{"type":"step-finish","reason":"stop","cost":0,"tokens":{"input":987,"output":3,"reasoning":186,"cache":{"read":8960,"write":0}}}}`,
	)
	if st.Session() != "ses_example000000000000000002" || st.last != "Три" || !st.done {
		t.Fatalf("итог потока: %+v", st)
	}
	tool := evs[0]
	if tool.Kind != "tool" || tool.Tool != "read" || tool.Status != "ok" || tool.Ms != 250 || tool.Detail != "Read file a.txt" {
		t.Fatalf("инструмент: %+v", tool)
	}
	if evs[2].Kind != "usage" || evs[2].Input != 8981 || evs[4].Input != 987 || evs[4].Cached != 8960 {
		t.Fatalf("токены: %+v", evs)
	}
	if toolKind("grep") != "search" || toolKind("websearch") != "web" || toolKind("execute") != "other" {
		t.Fatalf("виды инструментов")
	}
}

func TestIsolationArgs(t *testing.T) {
	args := isolationArgs([]string{"confluence", "generic:jira"}, []string{"/s/ponytail/SKILL.md"})
	joined := strings.Join(args, " ")
	for _, want := range []string{`mcp_servers={"confluence"={enabled=false},"generic:jira"={enabled=false}}`, `skills.config=[{path="/s/ponytail/SKILL.md",enabled=false}]`, "--disable plugins --disable apps --disable hooks"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("ожидалось %q в %q", want, joined)
		}
	}
	if len(isolationArgs(nil, nil)) != 6 {
		t.Fatalf("без серверов и скиллов остаются только --disable: %v", isolationArgs(nil, nil))
	}
}

func TestSkillFiles(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "a", "nested"), 0o755)
	os.WriteFile(filepath.Join(root, "a", "SKILL.md"), nil, 0o644)
	os.WriteFile(filepath.Join(root, "a", "nested", "SKILL.md"), nil, 0o644)
	os.WriteFile(filepath.Join(root, "a", "README.md"), nil, 0o644)
	got := skillFiles(root, filepath.Join(root, "missing"))
	if len(got) != 2 || !strings.HasSuffix(got[0], "a/SKILL.md") || !strings.HasSuffix(got[1], "nested/SKILL.md") {
		t.Fatalf("файлы скиллов: %v", got)
	}
}

func TestReviewerConfig(t *testing.T) {
	names, err := mcpServers([]byte(`[{"info":{"mcp":{"servers":{"generic:jira":{},"grafana":{}}}}},{"info":{"permissions":[]}},{"info":{"mcp":{"servers":{"nova":{}}}}}]`))
	if err != nil || strings.Join(names, ",") != "generic:jira,grafana,nova" {
		t.Fatalf("серверы: %v %v", names, err)
	}
	var cfg struct {
		Agent map[string]struct {
			Mode        string              `json:"mode"`
			Permissions []map[string]string `json:"permissions"`
		} `json:"agent"`
		MCP struct {
			Servers map[string]struct{ Enabled bool } `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(reviewerConfig(names), &cfg); err != nil {
		t.Fatal(err)
	}
	a := cfg.Agent["hz-reviewer"]
	if a.Mode != "primary" || len(a.Permissions) != 4 || a.Permissions[0]["effect"] != "deny" || cfg.MCP.Servers["grafana"].Enabled {
		t.Fatalf("конфиг агента: %+v", cfg)
	}
}
