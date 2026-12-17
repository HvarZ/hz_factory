package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hz/internal/contract"
	"hz/internal/flows"
	"hz/internal/git"
	"hz/internal/store"
)

func scenario(t *testing.T, name string) *fixture {
	t.Helper()
	fx := newFixture(t, "review")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	doc, err := flows.Read(name)
	if err != nil {
		t.Fatal(err)
	}
	fx.g, err = flows.Parse([]byte(doc.YAML))
	if err != nil {
		t.Fatal(err)
	}
	fx.run.State.Steps = nil
	fx.run.State.External = true
	fx.run.State.SessionID = ""
	fx.run.State.FlowYAML = doc.YAML
	fx.run.State.Flow = name
	if err := fx.run.Save(); err != nil {
		t.Fatal(err)
	}
	return fx
}
func TestExternalDevelopment(t *testing.T) {
	fx := scenario(t, "develop")
	fx.fake.add("review.task", reviewed(nil, blocker("Проблема")), reviewed([]contract.Prev{{ID: "review.task-r1-1", Status: "fixed"}}))
	fx.fake.add("review.code", approve(), approve())
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	if fx.run.State.PendingWriter != "writer" || fx.run.State.Publication != nil || len(fx.fake.called("writer")) > 0 {
		t.Fatal(fx.run.State)
	}
	before, _ := git.HEAD(fx.wt)
	report := contract.Report{Fixes: []contract.Ref{{ID: "review.task-r1-1", What: "Исправлено"}}}
	if err := fx.runner().Returned(before, report, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	p := fx.run.State.Publication
	if fx.status() != "waiting" || p == nil || p.Kind != "gitlab.draft" || len(fx.fake.called("review.task")) != 2 || fx.ledger()[0].State != "confirmed" {
		t.Fatal(fx.run.State)
	}
}

func TestExternalFixAndReview(t *testing.T) {
	fx := scenario(t, "fix-and-review")
	id := "review.code-r1-1"
	style := contract.Issue{Kind: "convention", Severity: "nit", File: "a.txt", Title: "Лишний комментарий", Rationale: "Повторяет код"}
	fx.fake.add("review.code", reviewed(nil, blocker("Ошибка")), reviewed([]contract.Prev{{ID: id, Status: "fixed"}}))
	fx.fake.add("review.task", approve(), approve())
	fx.fake.add("review.rules", approve(), reviewed(nil, style))
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	checkReviewWorkers(t, fx)
	if fx.run.State.PendingWriter != "writer" {
		t.Fatal("замечание Astra должно вернуться текущему writer")
	}
	before, err := git.HEAD(fx.wt)
	if err != nil {
		t.Fatal(err)
	}
	report := contract.Report{Fixes: []contract.Ref{{ID: id, What: "Исправлено"}}}
	if err := fx.runner().Returned(before, report, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	l := fx.ledger()
	if fx.status() != "done" || len(fx.fake.calls) != 6 || len(l) != 2 || l[0].State != "confirmed" || l[1].Node != "review.rules" || l[1].Severity != "nit" {
		t.Fatalf("замечание по стилю должно остаться в отчёте без нового цикла: %s %+v", fx.status(), l)
	}
}

func TestReadOnlyMR(t *testing.T) {
	fx := scenario(t, "review-mr")
	head, _ := git.HEAD(fx.wt)
	fx.run.State.MR = &store.MR{Head: head}
	fx.fake.add("review.code", approve())
	fx.fake.add("review.task", reviewed(nil, blocker("Проблема")))
	fx.fake.add("review.rules", reviewed(nil, blocker("Проблема")))
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	p := fx.run.State.Publication
	if p == nil || len(p.Comments) != 1 || !strings.Contains(p.Comments[0].Body, "Проблема") || len(fx.ledger()) != 2 {
		t.Fatal(fx.run.State)
	}
	steps := fx.run.State.Steps
	if len(steps) != 5 || steps[0].Node != "source" || steps[4].Node != "triage" || steps[4].Result != "done" || fx.status() != "waiting" {
		t.Fatal(steps)
	}
	var result triageOut
	if err := store.ReadJSON(fx.run.Path(steps[4].Dir, "output.json"), &result); err != nil || result.Outcome != "collected" || len(result.Blocking) != 2 {
		t.Fatalf("потерян результат решения: %+v %v", result, err)
	}
	checkReviewWorkers(t, fx)
	if err := fx.cycle(false); err != nil || len(fx.fake.calls) != 3 {
		t.Fatal(err)
	}
}

func TestMRNoComments(t *testing.T) {
	fx := scenario(t, "review-mr")
	head, _ := git.HEAD(fx.wt)
	fx.run.State.MR = &store.MR{Head: head}
	fx.run.State.CodexComments = true
	for _, id := range []string{"review.code", "review.task", "review.rules"} {
		fx.fake.add(id, approve())
	}
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	if fx.status() != "done" || fx.run.State.Publication != nil || len(fx.fake.calls) != 3 {
		t.Fatal(fx.run.State)
	}
}

func TestCustomReviewer(t *testing.T) {
	fx := scenario(t, "review")
	fx.g.Nodes["third"] = fx.g.Nodes["review.task"]
	fx.g.Nodes["third"].Instructions = "Проверить API"
	fx.g.Nodes["third"].Reasoning = "high"
	fx.g.Edges[0].To = append(fx.g.Edges[0].To, "third")
	edge := fx.g.Edges[1]
	edge.From = "third"
	fx.g.Edges = append(fx.g.Edges, edge)
	fx.fake.add("review.task", approve())
	fx.fake.add("review.code", approve())
	fx.fake.add("third", reviewed(nil, blocker("нет теста")))
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	calls := fx.fake.called("third")
	if len(calls) != 1 || calls[0].Reasoning != "high" || !strings.Contains(calls[0].Prompt, "Проверить API") || fx.status() != "done" || len(fx.ledger()) != 1 {
		t.Fatal(fx.run.State)
	}
}

func TestWorkerPromptText(t *testing.T) {
	fx := scenario(t, "fix-and-review")
	text := "Проверь обработку таймаутов.\nОставь {{.task}} и {{ как есть."
	n := fx.g.Nodes["review.code"]
	n.PromptText = &text
	n.Instructions = "Учти лимиты API"
	fx.fake.add("review.code", approve())
	fx.fake.add("review.task", approve())
	fx.fake.add("review.rules", approve())
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	prompt := fx.fake.called("review.code")[0].Prompt
	for _, part := range []string{text, n.Instructions, "# reviewer hz", "`task`", "`diff`", "`schema`", `"verdict"`} {
		if !strings.Contains(prompt, part) {
			t.Errorf("в промпте нет %q", part)
		}
	}
	if strings.Contains(prompt, "# Ревью: посмотреть в код") || strings.Contains(fx.fake.called("review.task")[0].Prompt, text) {
		t.Fatal("изменённый текст должен заменить только проверку кода")
	}
}

func TestOptionalOpenCodeWorker(t *testing.T) {
	fx := scenario(t, "fix-and-review")
	cfg := filepath.Dir(flows.Dir())
	if err := os.MkdirAll(cfg, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "workers.yaml"), []byte("rules: {harness: opencode, model: demo/model, reasoning: high}"), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := flows.Read("fix-and-review")
	if err != nil {
		t.Fatal(err)
	}
	fx.g, err = flows.Parse([]byte(d.YAML))
	if err != nil {
		t.Fatal(err)
	}
	fx.run.State.FlowYAML = d.YAML
	for _, id := range []string{"review.code", "review.task", "review.rules"} {
		fx.fake.add(id, approve())
	}
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	calls := fx.fake.called("review.rules")
	if len(calls) != 1 || calls[0].Model != "demo/model" || calls[0].Reasoning != "high" || fx.g.Nodes["review.rules"].Harness != "opencode" {
		t.Fatal("параметры воркера не дошли до адаптера")
	}
}
