package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hz/internal/flows"
	"hz/internal/harness"
	"hz/internal/store"
)

func TestNativeChatCycle(t *testing.T) {
	for _, id := range []string{"opencode", "claude"} {
		t.Run(id, func(t *testing.T) {
			home, root, write, _ := submitFixture(t)
			for _, key := range []string{"HZ_CODEX", "HZ_OPENCODE", "HZ_CLAUDE"} {
				t.Setenv(key, filepath.Join(home, "missing"))
			}
			path := filepath.Join(home, "fake-"+id)
			t.Setenv("HZ_"+strings.ToUpper(id), path)
			write(path, `#!/bin/sh
set -eu
if [ "$1" = debug ]; then echo '[]'; exit; fi
cat >/dev/null
if grep -q first a.txt; then
 answer='{"verdict":"request_changes","summary":"test","changes":[],"previous":[],"issues":[{"kind":"bug","severity":"major","title":"test","file":"a.txt","line":1,"rationale":"broken","suggested_fix":null}]}'
else
 answer='{"verdict":"approve","summary":"ok","changes":[],"previous":[],"issues":[]}'
fi
if [ "$1" = run ]; then
 test -f "$OPENCODE_CONFIG"
 echo "$answer" | sed 's/"/\\"/g; s/^/{"type":"text","part":{"text":"/; s/$/"}}/'
 echo '{"type":"step_finish","part":{"reason":"stop"}}'
else
 test "$1" = "-p"
 printf '{"type":"result","subtype":"success","structured_output":%s}\n' "$answer"
fi
`)
			if err := run([]string{"init"}); err != nil {
				t.Fatal(err)
			}
			c, _, err := flows.DefaultWriter()
			if err != nil || c.ID != id {
				t.Fatal(c, err)
			}
			body, err := os.ReadFile(c.SkillPath())
			if err != nil || !strings.Contains(string(body), "--writer "+id) || !strings.Contains(string(body), "$ARGUMENTS") || strings.Contains(string(body), "$hz") {
				t.Fatal("native command", err)
			}
			if err := run([]string{"doctor"}); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"init", "--skill-only", "--writer", "codex"}); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"fix-and-review", "review", "develop", "review-mr"} {
				doc, err := flows.Read(name)
				if err != nil || strings.Contains(doc.YAML, "harness: codex") {
					t.Fatal(name, err)
				}
				g, err := flows.Parse([]byte(doc.YAML))
				if err != nil || flows.Writer(g).ID != id {
					t.Fatal(name, err)
				}
			}
			if err := run([]string{"new", "task"}); err == nil || !strings.Contains(err.Error(), "/hz") {
				t.Fatal(err)
			}
			if err := run([]string{"submit", "--flow", "fix-and-review", "--writer", "codex", "--task", "test", "--", "a.txt"}); err == nil {
				t.Fatal("wrong chat")
			}
			if len(store.List(root)) > 0 {
				t.Fatal("created task before validation")
			}
			if err := run([]string{"submit", "--flow", "fix-and-review", "--writer", id, "--task", "test", "--", "a.txt"}); err != nil {
				t.Fatal(err)
			}
			tasks := store.List(root)
			if len(tasks) != 1 || tasks[0].State.PendingWriter != "writer" || tasks[0].State.Writer != id {
				t.Fatal("expected handoff", tasks)
			}
			st := tasks[0].State
			// A later default change must not affect the next cycle.
			codex, _ := harness.Lookup("codex")
			if err := flows.SetWriter(codex); err != nil {
				t.Fatal(err)
			}
			write("a.txt", "second")
			report := filepath.Join(home, "report.json")
			write(report, `{"fixes":[{"id":"review.task-r1-1","what":"fixed"},{"id":"review.code-r1-1","what":"fixed"},{"id":"review.rules-r1-1","what":"fixed"}]}`)
			if err := run([]string{"next", "--report", report, st.ID, "a.txt"}); err != nil {
				t.Fatal(err)
			}
			task, err := store.Load(root, st.ID)
			if err != nil || task.State.Status != "done" || task.State.Writer != id {
				t.Fatal(err, task.State.Status, task.State.Reason)
			}
		})
	}
}
