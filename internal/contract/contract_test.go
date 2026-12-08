package contract

import (
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	hz "hz"
)

func compile(t *testing.T, name string) *jsonschema.Schema {
	t.Helper()
	b, err := hz.FS.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Compile(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestParseVerdict(t *testing.T) {
	s := compile(t, "schemas/verdict.json")
	ok := `{"verdict":"request_changes","summary":"x","changes":[{"what":"a","basis":"none","risk":"unsafe","why":"нужно объяснить"}],
	  "previous":[],"issues":[{"kind":"unasked","severity":"blocker","file":"a.go","line":null,"title":"t","rationale":"r","suggested_fix":null}]}`
	var v Verdict
	if err := Parse(s, ok, &v); err != nil {
		t.Fatalf("верный вердикт не принят: %v", err)
	}
	if v.UnaskedGap() != 0 || v.Issues[0].Severity != "blocker" {
		t.Fatalf("разбор: %+v", v)
	}
	v = Verdict{}
	if err := Parse(s, "```json\n"+ok+"\n```", &v); err != nil {
		t.Fatalf("блок разметки должен сниматься: %v", err)
	}
}

func TestVerdictRejects(t *testing.T) {
	s := compile(t, "schemas/verdict.json")
	bad := map[string]string{
		"не JSON":           `одобряю`,
		"лишнее поле":       `{"verdict":"approve","summary":"","changes":[],"previous":[],"issues":[],"extra":1}`,
		"нет изменений":     `{"verdict":"approve","summary":"","previous":[],"issues":[]}`,
		"чужая серьёзность": `{"verdict":"approve","summary":"","changes":[],"previous":[],"issues":[{"kind":"bug","severity":"huge","file":"a","title":"t","rationale":"r"}]}`,
		"чужое основание":   `{"verdict":"approve","summary":"","changes":[{"what":"a","basis":"maybe"}],"previous":[],"issues":[]}`,
	}
	for name, text := range bad {
		var v Verdict
		if err := Parse(s, text, &v); err == nil {
			t.Errorf("%s: должен быть отвергнут", name)
		}
	}
}

func TestStrict(t *testing.T) {
	for _, name := range []string{"schemas/verdict.json", "schemas/round.json"} {
		b, _ := hz.FS.ReadFile(name)
		if err := Strict(b); err != nil {
			t.Errorf("%s должен годиться для codex --output-schema: %v", name, err)
		}
	}
	loose := []byte(`{"type":"object","additionalProperties":false,"required":["a"],"properties":{"a":{"type":"string"},"b":{"type":"string"}}}`)
	if err := Strict(loose); err == nil || !strings.Contains(err.Error(), "b") {
		t.Errorf("необязательное свойство должно ловиться: %v", err)
	}
	open := []byte(`{"type":"object","required":["a"],"properties":{"a":{"type":"string"}}}`)
	if err := Strict(open); err == nil {
		t.Errorf("объект без additionalProperties: false должен ловиться")
	}
}

func TestNullsAreFine(t *testing.T) {
	s := compile(t, "schemas/verdict.json")
	var v Verdict
	text := `{"verdict":"approve","summary":"","changes":[{"what":"a","basis":"task","risk":null,"why":null}],"previous":[{"id":"x","status":"fixed","comment":null}],"issues":[{"kind":"bug","severity":"nit","file":"a","line":null,"title":"t","rationale":"r","suggested_fix":null}]}`
	if err := Parse(s, text, &v); err != nil {
		t.Fatalf("null вместо необязательного поля — норма: %v", err)
	}
	if v.Changes[0].Risk != "" || v.Issues[0].Line != 0 || v.Previous[0].Comment != "" {
		t.Fatalf("разбор null: %+v", v)
	}
}

func TestParseReport(t *testing.T) {
	s := compile(t, "schemas/round.json")
	var r Report
	report := `{"summary":"s","ready":true,"assumptions":["решил сам"],"fixes":[{"id":"review.codex-r1-1","what":"исправил"}],"declined":[],"question":null}`
	if err := Parse(s, report, &r); err != nil {
		t.Fatalf("верный отчёт не принят: %v", err)
	}
	if r.Question != nil || r.Fixes[0].ID != "review.codex-r1-1" {
		t.Fatalf("разбор: %+v", r)
	}
	question := `{"summary":"","ready":false,"assumptions":[],"fixes":[],"declined":[],"question":{"text":"как?","why_blocked":"нет доступа","options":["а","б"]}}`
	r = Report{}
	if err := Parse(s, question, &r); err != nil {
		t.Fatalf("вопрос не принят: %v", err)
	}
	if r.Question == nil || len(r.Question.Options) != 2 {
		t.Fatalf("разбор вопроса: %+v", r)
	}
	for name, text := range map[string]string{
		"один вариант": strings.Replace(question, `"options":["а","б"]`, `"options":["а"]`, 1),
		"без вопроса":  strings.Replace(report, `"question":null`, "", 1),
	} {
		r = Report{}
		if err := Parse(s, text, &r); err == nil {
			t.Errorf("%s: должен быть отвергнут", name)
		}
	}
}
