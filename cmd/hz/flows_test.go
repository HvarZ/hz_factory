package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"hz/internal/flows"
	"hz/internal/git"
	"hz/internal/harness"
	"hz/internal/store"
)

func submitFixture(t *testing.T) (string, string, func(string, string), func(...string) string) {
	t.Helper()
	home, root := t.TempDir(), t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("HZ_CLAUDE", filepath.Join(home, "missing-claude"))
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("HZ_STATE", filepath.Join(home, "state"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("HZ_CODEX", filepath.Join(home, "fake-codex"))
	t.Setenv("HZ_OPENCODE", filepath.Join(home, "fake-codex"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(os.Getenv("GIT_CONFIG_GLOBAL"), "[user]\nname=Test\nemail=t@example.org\n")
	gitCmd := func(args ...string) string {
		t.Helper()
		b, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, b)
		}
		return string(b)
	}
	gitCmd("init", "-b", "main", "-q")
	write("a.txt", "before")
	gitCmd("add", "a.txt")
	gitCmd("commit", "-qm", "начало")
	write("hz.yaml", "base: main\ngate: test -f a.txt\n")
	write("a.txt", "first")
	write("other.txt", "не включать")
	gitCmd("add", "other.txt")
	write(os.Getenv("HZ_CODEX"), `#!/bin/sh
if [ "$1" = "mcp" ]; then echo '[]'; exit; fi
cat >/dev/null
while [ "$1" != "-o" ] && [ "$#" -gt 0 ]; do shift; done
if [ "$#" -eq 0 ]; then exit 1; fi
if grep -q first a.txt; then
echo '{"verdict":"request_changes","summary":"test","changes":[],"previous":[],"issues":[{"kind":"bug","severity":"major","title":"test","file":"a.txt","line":1,"rationale":"broken","suggested_fix":null}]}' > "$2"
else
echo '{"verdict":"approve","summary":"ok","changes":[],"previous":[{"id":"review.task-r1-1","status":"fixed","comment":null}],"issues":[]}' > "$2"
fi
echo '{"type":"turn.completed"}'
`)
	return home, root, write, gitCmd
}

func TestSubmitAndReturn(t *testing.T) {
	home, root, write, gitCmd := submitFixture(t)
	index := gitCmd("diff", "--cached")
	doc, err := flows.Read("develop")
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.Replace(doc.YAML, "graph: develop", "graph: custom", 1)
	if _, err := flows.Save(raw, ""); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"submit", "--flow", "custom", "--task", "SUP-123 тест", "--", "a.txt"}); err != nil {
		t.Fatal(err)
	}
	tasks := store.List(root)
	if len(tasks) != 1 || tasks[0].State.PendingWriter != "writer" {
		t.Fatalf("задачи %v", tasks)
	}
	st := tasks[0].State
	if _, err := os.Stat(filepath.Join(st.Worktree, "other.txt")); !os.IsNotExist(err) {
		t.Fatal("включены посторонние изменения")
	}
	if err := os.Remove(filepath.Join(flows.Dir(), "custom.yaml")); err != nil {
		t.Fatal(err)
	}
	write("a.txt", "second")
	report := filepath.Join(home, "report.json")
	write(report, `{"fixes":[{"id":"review.task-r1-1","what":"решено"},{"id":"review.code-r1-1","what":"решено"}]}`)
	if err := run([]string{"next", "--report", report, st.ID, "a.txt"}); err != nil {
		t.Fatal(err)
	}
	task, err := store.Load(root, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if task.State.Publication == nil || task.State.Publication.Kind != "gitlab.draft" {
		t.Fatalf("%v", task.State)
	}
	if err := run([]string{"publish", st.ID}); err != nil {
		t.Fatal(err)
	}
	if index != gitCmd("diff", "--cached") || gitCmd("branch", "--show-current") != "main\n" {
		t.Fatal("ветка или индекс изменены")
	}
	if sha, _ := git.HEAD(root); sha != st.BaseSHA {
		t.Fatal("изменился HEAD основной ветки")
	}
}

func TestMRInChat(t *testing.T) {
	for _, c := range harness.Connectors {
		t.Run(c.ID, func(t *testing.T) { testMRInChat(t, c) })
	}
}
func testMRInChat(t *testing.T, c harness.Connector) {
	home, root, write, gitCmd := submitFixture(t)
	t.Setenv(c.SessionEnv, "original")
	t.Setenv("HZ_GITLAB_URL", "")
	t.Setenv("HZ_GITLAB_TOKEN", "")
	base := strings.TrimSpace(gitCmd("rev-parse", "HEAD"))
	gitCmd("commit", "-qm", "MR", "--", "a.txt")
	head := strings.TrimSpace(gitCmd("rev-parse", "HEAD"))
	gitCmd("update-ref", "refs/merge-requests/42/head", head)
	gitCmd("remote", "add", "origin", root)
	// Fetch работает с локальным репозиторием, подменяем только адрес для сверки с MCP.
	write(filepath.Join(home, "git"), `#!/bin/sh
if [ "$*" = "remote get-url origin" ]; then echo git@gitlab.example.org:team/api.git; exit; fi
exec "$REAL_GIT" "$@"
`)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REAL_GIT", realGit)
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	doc, err := flows.Read("review-mr")
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.Replace(doc.YAML, "kind: source", "kind: source, harness: "+c.ID, 1)
	if _, err = flows.Save(strings.Replace(raw, "graph: review-mr", "graph: mr-test", 1), ""); err != nil {
		t.Fatal(err)
	}
	url := "https://gitlab.example.org/team/api/-/merge_requests/42"
	data := filepath.Join(home, "mr.json")
	write(data, fmt.Sprintf(`{"iid":42,"web_url":%q,"state":"opened","title":"Фикс","target_branch":"main","sha":%q,"diff_refs":{"base_sha":%q,"start_sha":%q,"head_sha":%q}}`, url, head, base, base, head))
	if err := run([]string{"submit", "--flow", "mr-test", "--mr", url, "--mr-data", data}); err != nil {
		t.Fatal(err)
	}
	tasks := store.List(root)
	if len(tasks) != 1 {
		t.Fatal(tasks)
	}
	st := tasks[0].State
	if !st.SessionComments || st.CodexComments != (c.ID == "codex") || st.Writer != c.ID || st.Status != "waiting" || st.SessionID != "original" || st.Publication == nil || len(st.Publication.Comments) != 1 {
		t.Fatal(st)
	}
	if err := run([]string{"publish", "--confirm", st.ID}); err == nil || !strings.Contains(err.Error(), "original "+c.Name+" session") {
		t.Fatalf("отправка в обход Codex: %v", err)
	}
	t.Setenv(c.SessionEnv, "other")
	if err := run([]string{"publish", st.ID}); err == nil {
		t.Fatal("продолжение в чужой сессии")
	}
	t.Setenv(c.SessionEnv, "original")
	if err := run([]string{"publish", st.ID}); err != nil {
		t.Fatal(err)
	}
	record := func(sha, id, text string, done bool) error {
		t.Helper()
		sent := map[string]string{}
		if id != "" {
			sent[id] = text
		}
		if err := store.WriteJSON(data, map[string]any{"sha": sha, "sent": sent, "done": done}); err != nil {
			t.Fatal(err)
		}
		return run([]string{"publish", "--record", data, st.ID})
	}
	id := st.Publication.Comments[0].ID
	if record(base, id, "текст", false) == nil || record(head, "unknown", "текст", false) == nil {
		t.Fatal("принят чужой отчёт")
	}
	if err := record(head, id, "Сообщение по моим правилам", false); err != nil {
		t.Fatal(err)
	}
	if record(head, id, "другая версия", false) == nil {
		t.Fatal("изменён уже отправленный текст")
	}
	if err := record(head, "", "", true); err != nil {
		t.Fatal(err)
	}
	task, err := store.Load(root, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := task.State.Publication
	if task.State.Status != "done" || p.URL != url || !p.Comments[0].Sent || p.Comments[0].Body != "Сообщение по моим правилам" {
		t.Fatal(task.State)
	}
}

func TestRestoreBeforeSnapshots(t *testing.T) {
	e := &env{}
	if err := e.restore(&store.Run{}); err != nil {
		t.Fatal(err)
	}
	if e.g.Nodes["review.opencode"].Harness != "opencode" || e.g.Nodes["review.codex"].Harness != "codex" || len(e.g.Into("triage")) != 2 {
		t.Fatal("изменился граф старой задачи")
	}
}
