package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeWorker(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "in")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	schema := filepath.Join(input, "schema.json")
	if err := os.WriteFile(schema, []byte(`{"type":"object"}`), 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "claude")
	t.Setenv("HZ_CLAUDE", bin)
	t.Setenv("CLAUDECODE", "1")
	script := `#!/bin/sh
set -e
test -z "$CLAUDECODE" || exit 1
test "$(cat)" = prompt
printf '%s\n' "$@" > args
echo '{"type":"system","subtype":"init","session_id":"test"}'
echo '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"1","name":"Read"}]}}'
echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"1"}]}}'
echo '{"type":"result","subtype":"success","result":"ignored","structured_output":{"answer":true},"usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":3}}'
`
	c, _ := Lookup("claude")
	sp := Spec{Dir: dir, Worktree: dir, Schema: schema, Prompt: "prompt", Model: "sonnet", Reasoning: "max", ReadOnly: true, Isolated: true}
	run := func(body string) (Result, error) {
		if err := os.WriteFile(bin, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		agent, err := c.New()
		if err != nil {
			t.Fatal(err)
		}
		return agent.Run(t.Context(), sp)
	}
	res, err := run(script)
	if err != nil || !res.OK || res.Text != `{"answer":true}` || res.Session != "test" {
		t.Fatal(res, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil {
		t.Fatal(err)
	}
	args := strings.ReplaceAll(string(data), "\n", " ")
	for _, flag := range []string{"--strict-mcp-config", "--permission-mode dontAsk", "--disable-slash-commands", "--no-session-persistence", "--tools Read,Glob,Grep ", "--add-dir " + input, "--json-schema", "--model sonnet", "--effort max"} {
		if !strings.Contains(args, flag) {
			t.Error(flag, args)
		}
	}
	ev := readEvents(t, filepath.Join(dir, "events.jsonl"))
	if len(ev) < 5 || ev[1].Tool != "read" || ev[2].Status != "ok" || ev[3].Cached != 3 {
		t.Fatal(ev)
	}
	for _, bad := range []string{script + "exit 1\n", strings.Replace(script, "success", "error", 1), "#!/bin/sh\nexit 0\n"} {
		if _, err := run(bad); err == nil {
			t.Fatal("accepted incomplete or failed review")
		}
	}
	sp.ReadOnly = false
	if _, err := run(script); err == nil {
		t.Fatal("write access")
	}
}

func TestOpenCodeVariant(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "oc")
	script := `#!/bin/sh
if [ "$1" = debug ]; then echo '[]'; exit; fi
cat >/dev/null
echo "$*" > args
echo '{"type":"text","part":{"text":"ok"}}'
echo '{"type":"step_finish","part":{"reason":"stop"}}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c := OpenCode{Bin: bin}
	sp := Spec{Worktree: dir, Dir: dir, ReadOnly: true, Isolated: true, Model: "test/model", Reasoning: "high"}
	if _, err := c.Run(t.Context(), sp); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil || !strings.Contains(string(args), "--model test/model#high") {
		t.Fatal(string(args), err)
	}
}
