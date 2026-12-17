package flows

import (
	"strings"
	"testing"
)

func TestTemplates(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	list, err := List()
	if err != nil || len(list) < 4 {
		t.Fatal(list, err)
	}
	for _, d := range list {
		if d.Error != "" || !d.Builtin || strings.Contains(d.YAML, "harness: opencode") || strings.Contains(d.YAML, "model:") {
			t.Fatal(d.Name, d.Error)
		}
	}
	mr, err := Read("review-mr")
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"kind: gate", "kind: command, run: true", "kind: action, uses: gitlab.draft"} {
		if _, err := Decode(strings.Replace(mr.YAML, "kind: source", sub, 1)); err == nil {
			t.Errorf("допущено %q для чужого MR", sub)
		}
	}
	legacy := strings.Replace(mr.YAML, "edges:", "  comments: { kind: action, uses: gitlab.comments }\nedges:", 1) + "\n  - { from: triage, when: done, to: comments }\n"
	if _, err := Decode(legacy); err == nil {
		t.Error("допущена повторная подготовка комментариев")
	}
	if _, err := Decode(strings.Replace(legacy, "comments: true, ", "", 1)); err != nil {
		t.Fatalf("старый граф MR должен загружаться: %v", err)
	}
	for _, bad := range []string{"../review", "test/name", ".", "..", ""} {
		if _, err := Read(bad); err == nil {
			t.Error("допущен путь", bad)
		}
	}
}
