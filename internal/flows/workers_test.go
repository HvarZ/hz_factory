package flows

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkerSettings(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := filepath.Dir(Dir())
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	set := func(raw string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "workers.yaml"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	def, err := Read("fix-and-review")
	if err != nil {
		t.Fatal(err)
	}
	set("code: {harness: opencode, model: demo/model, reasoning: high}\ntask: {model: other}\nrules: {harness: codex}")
	for _, name := range []string{"fix-and-review", "review-mr"} {
		d, err := Read(name)
		if err != nil {
			t.Fatal(err)
		}
		g, err := Parse([]byte(d.YAML))
		if err != nil {
			t.Fatal(err)
		}
		code := g.Nodes["review.code"]
		if code.Model != "demo/model" || code.Reasoning != "high" || code.Harness != "opencode" || g.Nodes["review.task"].Model != "other" || g.Nodes["review.rules"].Harness != "codex" {
			t.Fatal(g.Nodes)
		}
		if name == "fix-and-review" {
			if _, err := Save(d.YAML, def.Revision); err != ErrConflict {
				t.Fatal("устаревшая версия", err)
			}
			if _, err := Save(d.YAML, d.Revision); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, invalid := range []string{"code: {harnes: codex}", "unknown: {}", "rules: {harness: other}", "task: {reasoning: bad}", "task: {model: --flag}", "code: {}\n---\ntask: {}"} {
		set(invalid)
		if _, err := Read("review-mr"); err == nil {
			t.Error("допущено", invalid)
		}
		d, err := Read("fix-and-review")
		if err != nil || d.Builtin {
			t.Fatal("сломано локальное переопределение", err)
		}
		g, err := Parse([]byte(d.YAML))
		if err != nil || g.Nodes["review.code"].Model != "demo/model" {
			t.Fatal("настройки не сохранены", err)
		}
	}
}
