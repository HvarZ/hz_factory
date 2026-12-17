package graph

import (
	"strings"
	"testing"

	hz "hz"
)

const base = `version: 1
graph: t
entries: { review: gate }
nodes:
  gate: { kind: gate }
  review: { kind: harness, harness: codex, prompt: prompts/review-task.md, output: schemas/verdict.json }
  triage: { kind: triage }
edges:
  - { from: gate, when: pass, to: review }
  - { from: review, to: triage }
`

func mustLoad(t *testing.T, src string) *Graph {
	t.Helper()
	g, err := Load([]byte(src))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if ps := g.Validate(hz.FS); len(ps) > 0 {
		t.Fatalf("граф должен быть корректен, а нет: %v", ps)
	}
	return g
}

func TestDefaultGraph(t *testing.T) {
	b, err := hz.FS.ReadFile("graphs/fix-and-review.yaml")
	if err != nil {
		t.Fatal(err)
	}
	g := mustLoad(t, string(b))

	rc := g.Nodes["review.task"]
	if rc.Kind != "harness" || rc.Permissions != "read-only" || rc.MCP != "none" || rc.Skills != "none" ||
		rc.Skill != "skills/hz-reviewer/SKILL.md" || rc.Output != "schemas/verdict.json" || rc.Preset != "reviewer.isolated" {
		t.Fatalf("пресет не применился: %+v", rc)
	}
	if rc.Prompt != "prompts/review-task.md" || rc.Harness != "codex" {
		t.Fatalf("ключи узла должны побеждать пресет: %+v", rc)
	}
	if g.Nodes["review.rules"].Harness != "codex" || g.Nodes["triage"].MaxRounds != 6 {
		t.Fatalf("узлы прочитались неверно")
	}
	if got := g.Edges[1].Key(); got != "gate>review.code,review.task,review.rules:pass" {
		t.Fatalf("ключ ребра: %s", got)
	}
	if len(g.Into("triage")) != 3 || len(g.Into("nope")) != 0 {
		t.Fatalf("Into работает неверно")
	}
}

func TestBaseGraphShapes(t *testing.T) {
	g := mustLoad(t, base)
	if len(g.Edges[0].To) != 1 || g.Edges[0].To[0] != "review" || g.Edges[0].Line != 9 {
		t.Fatalf("скаляр в to и номер строки: %+v", g.Edges[0])
	}
}

func TestProblems(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"unknown connector", strings.Replace(base, "harness: codex", "harness: missing", 1), "unknown connector"},
		{"Claude effort", strings.Replace(base, "harness: codex", "harness: claude, reasoning: minimal", 1), "reasoning effort for Claude Code"},
		{"нет узла-приёмника", strings.Replace(base, "to: review }", "to: nope }", 1), `to: node "nope" does not exist`},
		{"недопустимое when", strings.Replace(base, "when: pass", "when: maybe", 1), `when: "maybe" is invalid`},
		{"два ребра без условия", strings.Replace(base, "  - { from: review, to: triage }", "  - { from: review, to: triage }\n  - { from: review, to: gate }", 1), "2 unconditional outgoing edges"},
		{"недостижимый узел", strings.Replace(base, "  triage:", "  orphan: { kind: command, run: x }\n  triage:", 1), "orphan: unreachable"},
		{"неизвестный ключ", strings.Replace(base, "kind: gate }", "kind: gate, timeoutx: 1 }", 1), "line 5: unknown key \"timeoutx\""},
		{"нет пресета", strings.Replace(base, "{ kind: gate }", "{ preset: nope, kind: gate }", 1), `preset "nope" does not exist`},
		{"нет файла схемы", strings.Replace(base, "schemas/verdict.json", "schemas/nope.json", 1), "points to a missing file"},
		{"start приёмником", strings.Replace(base, "to: review }", "to: start }", 1), "start can only be a source"},
		{"неизвестный вид", strings.Replace(base, "kind: gate }", "kind: magic }", 1), `unknown node kind "magic"`},
		{"when у start", strings.Replace(base, "  - { from: gate", "  - { from: start, when: pass, to: gate }\n  - { from: gate", 1), "edges from start cannot have a when condition"},
		{"нет приёмника", "version: 1\ngraph: t\nentries: { go: a }\nnodes:\n  a: { kind: command, run: x }\n  b: { kind: command, run: y }\nedges:\n  - { from: a, to: b }\n  - { from: b, to: a }\n", "cycle a → b → a needs a guard or a Decision node"},
		{"версия", strings.Replace(base, "version: 1", "version: 2", 1), "version: expected 1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			joined := problems(c.src)
			if !strings.Contains(joined, c.want) {
				t.Fatalf("ожидалось %q, got %q", c.want, joined)
			}
		})
	}
}

// problems возвращает все проблемы графа одной строкой: из Load и из Validate.
func problems(src string) string {
	g, err := Load([]byte(src))
	if err != nil {
		return err.Error()
	}
	var all []string
	for _, p := range g.Validate(hz.FS) {
		all = append(all, p.String())
	}
	return strings.Join(all, "\n")
}

func TestTypeErrorHasLine(t *testing.T) {
	if got := problems(strings.Replace(base, "kind: triage }", "kind: triage, max_rounds: six }", 1)); !strings.Contains(got, "line ") {
		t.Fatalf("ошибка типа должна содержать строку: %q", got)
	}
}

func TestGuardedCycleIsFine(t *testing.T) {
	mustLoad(t, "version: 1\ngraph: t\nentries: { go: a }\nnodes:\n  a: { kind: command, run: x }\n  b: { kind: command, run: y }\n  c: { kind: command, run: z }\nedges:\n  - { from: a, to: b }\n  - { from: b, to: a, guard: { max: 3 } }\n  - { from: a, when: fail, to: c }\n")
	mustLoad(t, "version: 1\ngraph: t\nentries: { go: a }\nnodes:\n  a: { kind: harness, harness: codex, prompt: prompts/review-task.md }\n  triage: { kind: triage }\nedges:\n  - { from: a, to: triage }\n  - { from: triage, when: continue, to: a }\n")
}

func TestPresetKeysMerge(t *testing.T) {
	g := mustLoad(t, `version: 1
graph: t
entries: { go: a }
presets:
  p: { kind: harness, harness: codex, permissions: read-only }
nodes:
  a: { preset: p, harness: opencode, prompt: prompts/review-task.md }
edges: []
`)
	a := g.Nodes["a"]
	if a.Kind != "harness" || a.Harness != "opencode" || a.Permissions != "read-only" {
		t.Fatalf("слияние пресета: %+v", a)
	}
}
