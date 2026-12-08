package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	hz "hz"
	"hz/internal/asks"
	"hz/internal/contract"
	"hz/internal/git"
	"hz/internal/graph"
	"hz/internal/harness"
	"hz/internal/store"
)

var ids int

// fake — поддельный харнес: отвечает заранее заготовленными сценариями, без вызова моделей.
type fake struct {
	mu     sync.Mutex
	script map[string][]func(ctx context.Context, sp harness.Spec) (harness.Result, error)
	calls  []harness.Spec
	inter  int
}

func (f *fake) add(node string, fns ...func(context.Context, harness.Spec) (harness.Result, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.script == nil {
		f.script = map[string][]func(context.Context, harness.Spec) (harness.Result, error){}
	}
	f.script[node] = append(f.script[node], fns...)
}

func (f *fake) Run(ctx context.Context, sp harness.Spec) (harness.Result, error) {
	f.mu.Lock()
	q := f.script[sp.Node]
	if len(q) == 0 {
		f.mu.Unlock()
		return harness.Result{}, fmt.Errorf("нет сценария для %s", sp.Node)
	}
	fn := q[0]
	f.script[sp.Node] = q[1:]
	f.calls = append(f.calls, sp)
	f.mu.Unlock()
	return fn(ctx, sp)
}

func (f *fake) Interactive(harness.Spec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inter++
	return "sess-1", nil
}

func (f *fake) FindSession(string) (string, error) { return "sess-1", nil }

func (f *fake) called(node string) []harness.Spec {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []harness.Spec
	for _, c := range f.calls {
		if c.Node == node {
			out = append(out, c)
		}
	}
	return out
}

// --- заготовки ответов ---

type stepFunc = func(context.Context, harness.Spec) (harness.Result, error)

func reply(v any) stepFunc {
	return func(context.Context, harness.Spec) (harness.Result, error) {
		b, _ := json.Marshal(v)
		return harness.Result{OK: true, Text: string(b)}, nil
	}
}

func approve() stepFunc {
	return reply(contract.Verdict{Verdict: "approve", Changes: []contract.Change{}, Previous: []contract.Prev{}, Issues: []contract.Issue{}})
}

func reviewed(prev []contract.Prev, issues ...contract.Issue) stepFunc {
	if prev == nil {
		prev = []contract.Prev{}
	}
	v := contract.Verdict{Verdict: "approve", Changes: []contract.Change{}, Previous: prev, Issues: issues}
	if len(issues) > 0 {
		v.Verdict = "request_changes"
	} else {
		v.Issues = []contract.Issue{}
	}
	return reply(v)
}

var seq int

func changeWorktree(sp harness.Spec) {
	seq++
	os.WriteFile(filepath.Join(sp.Worktree, fmt.Sprintf("fix%d.txt", seq)), []byte("x"), 0o644)
}

func fixes(ids ...string) stepFunc {
	return func(_ context.Context, sp harness.Spec) (harness.Result, error) {
		changeWorktree(sp)
		rep := contract.Report{Assumptions: []string{"решил сам"}, Fixes: []contract.Ref{}, Declined: []contract.Declined{}}
		for _, id := range ids {
			rep.Fixes = append(rep.Fixes, contract.Ref{ID: id, What: "поправил"})
		}
		return reply(rep)(nil, sp)
	}
}

func declines(id, reason string) stepFunc {
	return func(_ context.Context, sp harness.Spec) (harness.Result, error) {
		changeWorktree(sp)
		return reply(contract.Report{Assumptions: []string{}, Fixes: []contract.Ref{}, Declined: []contract.Declined{{ID: id, Reason: reason}}})(nil, sp)
	}
}

func asksHuman(text string, opts ...string) stepFunc {
	return func(_ context.Context, sp harness.Spec) (harness.Result, error) {
		changeWorktree(sp)
		return reply(contract.Report{Assumptions: []string{}, Fixes: []contract.Ref{}, Declined: []contract.Declined{},
			Question: &contract.Question{Text: text, WhyBlocked: "нет доступа", Options: opts}})(nil, sp)
	}
}

func garbage() stepFunc {
	return func(context.Context, harness.Spec) (harness.Result, error) {
		return harness.Result{OK: true, Text: "одобряю"}, nil
	}
}

func blocker(title string) contract.Issue {
	return contract.Issue{Kind: "bug", Severity: "blocker", File: "a.txt", Title: title, Rationale: "сломается"}
}

func unasked(file string) contract.Issue {
	return contract.Issue{Kind: "unasked", Severity: "blocker", File: file, Title: "сверх задачи: " + file, Rationale: "не просили"}
}

// --- стенд: настоящий git-репозиторий, worktree с работой писаря ---

type fixture struct {
	t       *testing.T
	root    string
	wt      string
	id      string
	run     *store.Run
	g       *graph.Graph
	fake    *fake
	answers []string
	asked   []asks.Ask
	log     []string
	gate    string
}

func gitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func newFixture(t *testing.T, status string) *fixture {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = hz test\n\temail = hz@test\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	root := t.TempDir()
	gitCmd(t, root, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("alpha\n"), 0o644)
	gitCmd(t, root, "add", ".")
	gitCmd(t, root, "commit", "-qm", "init")

	ids++
	fx := &fixture{t: t, root: root, id: fmt.Sprintf("20261208-1200-t%d", ids), fake: &fake{}, gate: "true"}
	fx.wt = filepath.Join(t.TempDir(), "wt")
	if err := git.WorktreeAdd(root, fx.wt, "hz/x", "main"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(fx.wt, "a.txt"), []byte("alpha\nbeta\n"), 0o644)
	os.WriteFile(filepath.Join(fx.wt, "new.txt"), []byte("n\n"), 0o644)
	if _, changed, err := git.CommitAll(fx.wt, "hz: писарь, круг 1"); err != nil || !changed {
		t.Fatalf("коммит писаря: %v %v", changed, err)
	}

	b, err := hz.FS.ReadFile("graphs/fix-and-review.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if fx.g, err = graph.Load(b); err != nil {
		t.Fatal(err)
	}
	if fx.run, err = store.Create(root, fx.id, "Сделать x", "main", "hz/x", fx.wt, store.Packet{Task: "Сделать x"}); err != nil {
		t.Fatal(err)
	}
	fx.run.State.Status, fx.run.State.SessionID = status, "sess-1"
	if status == "review" { // как после hz new: писарь отработал в терминале
		now := time.Now()
		fx.run.State.Steps = append(fx.run.State.Steps, store.Step{Dir: "nodes/writer/r1-1", Node: "writer", Round: 1,
			Mode: "interactive", Started: now.Add(-time.Minute), Ended: now, Status: "ok", Result: "ok"})
	}
	fx.run.Save()
	return fx
}

func (fx *fixture) runner() *Runner {
	fx.t.Helper()
	r, err := New(fx.run, fx.g, Deps{
		Harness: map[string]harness.Runner{"codex": fx.fake, "opencode": fx.fake},
		Assets:  hz.FS, Gate: fx.gate, Ask: fx.ask,
		Out:  func(f string, a ...any) { fx.log = append(fx.log, fmt.Sprintf(f, a...)) },
		Step: func(s store.Step) { fx.log = append(fx.log, "шаг "+s.Node+" "+s.Status) },
	})
	if err != nil {
		fx.t.Fatal(err)
	}
	return r
}

func (fx *fixture) ask(a asks.Ask) (string, error) {
	fx.asked = append(fx.asked, a)
	if len(fx.answers) == 0 {
		return "", errors.New("нет заготовленного ответа на: " + a.Text)
	}
	ans := fx.answers[0]
	fx.answers = fx.answers[1:]
	return ans, nil
}

func (fx *fixture) cycle(handoff bool) error {
	fx.t.Helper()
	err := fx.runner().Cycle(context.Background(), handoff)
	fx.run, _ = store.Load(fx.root, fx.id)
	return err
}

func (fx *fixture) ledger() ledger {
	var l ledger
	store.ReadJSON(fx.run.Path("ledger.json"), &l)
	return l
}

func (fx *fixture) openAsks() []asks.Ask {
	q, err := asks.Load(fx.run.Path("asks.json"))
	if err != nil {
		return nil
	}
	return q.Open()
}

func (fx *fixture) status() string { return fx.run.State.Status }

func TestConvergedInOneCircle(t *testing.T) {
	fx := newFixture(t, "review")
	fx.fake.add("review.codex", approve())
	fx.fake.add("review.opencode", approve())

	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	st := fx.run.State
	if st.Status != "done" || st.Outcome != "converged" || st.Round != 1 || len(fx.ledger()) != 0 || len(fx.openAsks()) != 0 {
		t.Fatalf("состояние: %+v", st)
	}
	nodes := map[string]bool{}
	for _, s := range st.Steps {
		nodes[s.Node+"="+s.Status] = true
	}
	for _, want := range []string{"gate=pass", "review.codex=ok", "review.opencode=ok", "triage=done"} {
		if !nodes[want] {
			t.Fatalf("нет шага %s, шаги %+v", want, st.Steps)
		}
	}
	if dirty, _ := git.Status(fx.wt); dirty != "" {
		t.Fatalf("ревьюеры не должны менять worktree")
	}
	for _, sp := range fx.fake.calls {
		if sp.Session != "" || !sp.ReadOnly || !sp.Isolated || sp.Schema == "" {
			t.Fatalf("ревьюер должен идти в пустом контексте и только читать: %+v", sp)
		}
		focus := "# Ревью: посмотреть в код"
		if sp.Node == "review.codex" {
			focus = "# Ревью: сверить дифф с задачей"
		}
		if !strings.Contains(sp.Prompt, "# Ревьюер hz") || !strings.Contains(sp.Prompt, focus) || !strings.Contains(sp.Prompt, "`diff`") || !strings.Contains(sp.Prompt, "`schema`") {
			t.Fatalf("промпт ревьюера: скилл, свой промпт шага, файлы: %s", sp.Prompt)
		}
	}
}

func TestFixLoop(t *testing.T) {
	fx := newFixture(t, "review")
	id := "review.codex-r1-1"
	fx.fake.add("review.codex", reviewed(nil, blocker("N+1")), reviewed([]contract.Prev{{ID: id, Status: "fixed"}}))
	fx.fake.add("review.opencode", approve(), approve())
	fx.fake.add("writer", fixes(id))

	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	st := fx.run.State
	if st.Status != "done" || st.Round != 2 || len(st.Assumptions) != 1 {
		t.Fatalf("состояние: %+v", st)
	}
	if l := fx.ledger(); len(l) != 1 || l[0].State != "confirmed" || l[0].ID != id {
		t.Fatalf("реестр: %+v", l)
	}
	if len(fx.fake.called("writer")) != 1 {
		t.Fatalf("писарь должен ходить один раз")
	}
	sp := fx.fake.called("writer")[0]
	if sp.Session != "sess-1" || sp.ReadOnly || sp.Isolated {
		t.Fatalf("писарь продолжает сессию с правами пользователя: %+v", sp)
	}
	for _, name := range []string{"task", "reviews", "blocking", "ledger", "schema"} {
		if !strings.Contains(sp.Prompt, "`"+name+"`") {
			t.Fatalf("в промпте писаря нет файла %s", name)
		}
	}
	if !strings.Contains(sp.Prompt, "# Писарь hz") {
		t.Fatalf("в промпте писаря нет скилла")
	}
	if dirty, _ := git.Status(fx.wt); dirty != "" {
		t.Fatalf("после писаря движок должен коммитить: %s", dirty)
	}
}

func TestBlockerDisputeEscalates(t *testing.T) {
	fx := newFixture(t, "review")
	id := "review.codex-r1-1"
	fx.fake.add("review.codex", reviewed(nil, blocker("без транзакции")),
		reviewed([]contract.Prev{{ID: id, Status: "still_disputed", Comment: "частичное обновление видно"}}),
		reviewed([]contract.Prev{{ID: id, Status: "still_disputed"}}))
	fx.fake.add("review.opencode", approve(), approve(), approve())
	fx.fake.add("writer", declines(id, "читатели идут через кэш"), declines(id, "через кэш"))
	fx.answers = []string{"Принять позицию писаря"}

	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	if len(fx.asked) != 1 || fx.asked[0].Kind != "dispute" || fx.asked[0].Ref != id {
		t.Fatalf("вопросы: %+v", fx.asked)
	}
	if !strings.Contains(fx.asked[0].Text, "через кэш") || !strings.Contains(fx.asked[0].Text, "частичное обновление") {
		t.Fatalf("в споре должны быть обе позиции: %s", fx.asked[0].Text)
	}
	if l := fx.ledger(); len(l) != 1 || l[0].State != "accepted" || len(l[0].History) < 4 {
		t.Fatalf("реестр: %+v", l)
	}
	if st := fx.run.State; st.Status != "done" || st.Outcome != "converged" || st.Round != 3 {
		t.Fatalf("состояние: %+v", st)
	}
}

func TestMajorDisputeClosesItself(t *testing.T) {
	fx := newFixture(t, "review")
	id := "review.opencode-r1-1"
	major := contract.Issue{Kind: "bug", Severity: "major", File: "a.txt", Title: "кэш не чистится", Rationale: "устареет"}
	fx.fake.add("review.opencode", reviewed(nil, major),
		reviewed([]contract.Prev{{ID: id, Status: "still_disputed"}}),
		reviewed([]contract.Prev{{ID: id, Status: "still_disputed"}}))
	fx.fake.add("review.codex", approve(), approve(), approve())
	fx.fake.add("writer", declines(id, "переписывает sync"), declines(id, "переписывает sync"))

	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	if len(fx.asked) != 0 {
		t.Fatalf("спор ниже блокера человека не зовёт: %+v", fx.asked)
	}
	if l := fx.ledger(); len(l) != 1 || l[0].State != "accepted" {
		t.Fatalf("реестр: %+v", l)
	}
	if st := fx.run.State; st.Status != "done" || st.Outcome != "converged" {
		t.Fatalf("состояние: %+v", st)
	}
}

func TestCirclesExhausted(t *testing.T) {
	fx := newFixture(t, "review")
	id := "review.codex-r1-1"
	fx.fake.add("review.codex", reviewed(nil, blocker("N+1")))
	for i := 0; i < 5; i++ {
		fx.fake.add("review.codex", reviewed([]contract.Prev{{ID: id, Status: "still_open"}}))
	}
	fx.fake.add("review.codex", reviewed([]contract.Prev{{ID: id, Status: "fixed"}}))
	for i := 0; i < 7; i++ {
		fx.fake.add("review.opencode", approve())
	}
	for i := 0; i < 6; i++ {
		fx.fake.add("writer", fixes(id))
	}
	fx.answers = []string{"Ещё круги (+2)"}

	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	if len(fx.asked) != 1 || fx.asked[0].Kind != "exhausted" || !strings.Contains(fx.asked[0].Text, "6 из 6") {
		t.Fatalf("вопросы: %+v", fx.asked)
	}
	if st := fx.run.State; st.Status != "done" || st.Round != 7 || st.MaxRounds != 8 {
		t.Fatalf("состояние: %+v", st)
	}
	if l := fx.ledger(); l[0].State != "confirmed" {
		t.Fatalf("реестр: %+v", l)
	}
}

func TestWriterQuestion(t *testing.T) {
	fx := newFixture(t, "review")
	id := "review.codex-r1-1"
	fx.fake.add("review.codex", reviewed(nil, blocker("N+1")), reviewed([]contract.Prev{{ID: id, Status: "fixed"}}))
	fx.fake.add("review.opencode", approve(), approve())
	fx.fake.add("writer", asksHuman("Добавлять новый индекс?", "да", "нет"), fixes(id))
	fx.answers = []string{"нет"}

	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	if len(fx.asked) != 1 || fx.asked[0].From != "writer" || len(fx.asked[0].Options) != 2 {
		t.Fatalf("вопросы: %+v", fx.asked)
	}
	calls := fx.fake.called("writer")
	if len(calls) != 2 {
		t.Fatalf("писарь должен ходить дважды: %d", len(calls))
	}
	answer, err := os.ReadFile(filepath.Join(calls[1].Dir, "in", "answer.md"))
	if err != nil || string(answer) != "нет" {
		t.Fatalf("ответ должен уйти писарю: %q %v", answer, err)
	}
	if fx.run.State.Status != "done" || fx.run.State.Answer != "" {
		t.Fatalf("состояние: %+v", fx.run.State)
	}
}

func TestGateFailsThreeTimesThenAsks(t *testing.T) {
	fx := newFixture(t, "review")
	marker := filepath.Join(fx.root, "marker")
	fx.gate = "test -f " + marker
	fx.fake.add("writer", fixes(), fixes(), fixes(), func(_ context.Context, sp harness.Spec) (harness.Result, error) {
		os.WriteFile(marker, []byte("1"), 0o644)
		return fixes()(nil, sp)
	})
	fx.fake.add("review.codex", approve())
	fx.fake.add("review.opencode", approve())
	fx.answers = []string{"Продолжить"}

	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	if len(fx.asked) != 1 || fx.asked[0].Kind != "guard" || fx.asked[0].Ref != "gate>writer:fail" {
		t.Fatalf("вопросы: %+v", fx.asked)
	}
	if len(fx.fake.called("writer")) != 4 {
		t.Fatalf("писарь ходит трижды до вопроса и ещё раз после: %d", len(fx.fake.called("writer")))
	}
	if st := fx.run.State; st.Status != "done" || st.Guards["gate>writer:fail"] != 1 {
		t.Fatalf("состояние: %+v", st)
	}
	if files, _ := os.ReadDir(filepath.Join(fx.fake.called("writer")[1].Dir, "in")); len(files) == 0 {
		t.Fatalf("у писаря после упавшего гейта должны быть входы")
	}
	if !strings.Contains(fx.fake.called("writer")[1].Prompt, "gate_log") {
		t.Fatalf("писарь после красного гейта получает лог: %s", fx.fake.called("writer")[1].Prompt)
	}
}

func TestStepFailsTwiceThenAsks(t *testing.T) {
	fx := newFixture(t, "review")
	fx.fake.add("review.opencode", garbage(), garbage(), approve())
	fx.fake.add("review.codex", approve())
	fx.answers = []string{"Продолжить"}

	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	calls := fx.fake.called("review.opencode")
	if len(calls) != 3 {
		t.Fatalf("две попытки, вопрос, ещё одна: %d", len(calls))
	}
	if !strings.Contains(calls[1].Prompt, "Предыдущий ответ не принят") || !strings.Contains(calls[1].Prompt, "не JSON") {
		t.Fatalf("вторая попытка должна видеть ошибку первой: %s", calls[1].Prompt[len(calls[1].Prompt)-400:])
	}
	if len(fx.asked) != 1 || fx.asked[0].Kind != "failed" || fx.asked[0].Ref != "review.opencode" {
		t.Fatalf("вопросы: %+v", fx.asked)
	}
	if fx.run.State.Status != "done" {
		t.Fatalf("состояние: %+v", fx.run.State)
	}
}

func TestHandoff(t *testing.T) {
	fx := newFixture(t, "writing")
	os.WriteFile(filepath.Join(fx.wt, "late.txt"), []byte("после attach\n"), 0o644)
	fx.fake.add("review.codex", approve())
	fx.fake.add("review.opencode", approve())
	fx.answers = []string{"На ревью"}

	if err := fx.cycle(true); err != nil {
		t.Fatal(err)
	}
	if len(fx.asked) != 1 || fx.asked[0].Kind != "handoff" || fx.asked[0].Options[0] != "На ревью" {
		t.Fatalf("вопросы: %+v", fx.asked)
	}
	if dirty, _ := git.Status(fx.wt); dirty != "" {
		t.Fatalf("на сдаче всё коммитится: %s", dirty)
	}
	if fx.run.State.Status != "done" {
		t.Fatalf("состояние: %+v", fx.run.State)
	}
}

func TestHandoffRedGate(t *testing.T) {
	fx := newFixture(t, "writing")
	fx.gate = "false"
	fx.fake.add("review.codex", approve())
	fx.fake.add("review.opencode", approve())
	fx.answers = []string{"Всё равно на ревью"}

	if err := fx.cycle(true); err != nil {
		t.Fatal(err)
	}
	if len(fx.asked) != 1 || fx.asked[0].Options[0] != "Вернуть писаря с логом" || fx.asked[0].Log == "" {
		t.Fatalf("вопросы: %+v", fx.asked)
	}
	gate, _ := fx.run.Last("gate")
	if gate.Status != "fail" || gate.Result != "pass" {
		t.Fatalf("красный гейт пропускается только по слову человека: %+v", gate)
	}
	if fx.run.State.Status != "done" {
		t.Fatalf("состояние: %+v", fx.run.State)
	}
}

func TestHandoffReturnToWriterAndPostpone(t *testing.T) {
	fx := newFixture(t, "writing")
	fx.fake.add("review.codex", approve())
	fx.fake.add("review.opencode", approve())
	fx.answers = []string{"Вернуться к писарю", "Отложить"}

	if err := fx.cycle(true); err != nil {
		t.Fatal(err)
	}
	if fx.fake.inter != 1 || len(fx.asked) != 2 || fx.run.State.SessionID != "sess-1" || fx.status() != "writing" {
		t.Fatalf("возврат к писарю и откладывание: inter=%d вопросы=%+v статус=%s", fx.fake.inter, fx.asked, fx.status())
	}

	// later: сдаём снова — гейт идёт заново, вопрос снова задаётся
	fx.answers = []string{"На ревью"}
	fx.log = nil
	if err := fx.cycle(true); err != nil {
		t.Fatal(err)
	}
	if fx.run.State.Status != "done" || fx.run.Count("gate", 1) != 3 { // сдача, возврат к писарю, снова сдача
		t.Fatalf("повторная сдача: %+v", fx.run.State)
	}
}

func TestHandoffNothingToReview(t *testing.T) {
	fx := newFixture(t, "writing")
	git.Reset(fx.wt)
	gitCmd(t, fx.wt, "reset", "-q", "--hard", "main")
	if err := fx.cycle(true); err != nil {
		t.Fatal(err)
	}
	if fx.status() != "writing" || len(fx.run.State.Steps) != 0 {
		t.Fatalf("нечего сдавать: %+v", fx.run.State)
	}
}

func TestResumeAfterCrash(t *testing.T) {
	fx := newFixture(t, "review")
	// состояние, каким оно осталось после закрытого терминала: гейт и codex готовы, opencode оборван
	now := time.Now()
	fx.run.State.Steps = append(fx.run.State.Steps,
		store.Step{Dir: "nodes/gate/r1-1", Node: "gate", Round: 1, Mode: "headless", Started: now, Ended: now, Status: "pass", Result: "pass"},
		store.Step{Dir: "nodes/review.codex/r1-1", Node: "review.codex", Round: 1, Mode: "headless", Started: now, Ended: now, Status: "ok", Result: "ok"},
		store.Step{Dir: "nodes/review.opencode/r1-1", Node: "review.opencode", Round: 1, Mode: "headless", Started: now, Status: "running"})
	os.MkdirAll(fx.run.Path("nodes/review.codex/r1-1"), 0o755)
	approve()(nil, harness.Spec{Dir: fx.run.Path("nodes/review.codex/r1-1")})
	fx.run.Save()
	fx.fake.add("review.opencode", approve())

	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	if len(fx.fake.called("review.opencode")) != 1 {
		t.Fatalf("повторяется только оборванный шаг: %+v", fx.fake.calls)
	}
	var broken store.Step
	for _, s := range fx.run.State.Steps {
		if s.Node == "review.opencode" && s.Status == "error" {
			broken = s
		}
	}
	last, _ := fx.run.Last("review.opencode")
	if fx.run.State.Status != "done" || last.Status != "ok" || broken.Summary != "прерван: терминал закрыт" {
		t.Fatalf("после перезапуска шаг повторяется, прерванный помечен: %+v / %+v", fx.run.State, broken)
	}
	if len(fx.fake.called("review.codex")) != 0 {
		t.Fatalf("готовые шаги не повторяются")
	}
}

func TestOutOfScopeMustBeFlagged(t *testing.T) {
	fx := newFixture(t, "review")
	fx.run.State.Packet.Scope = []string{"a.txt", "new.txt", "fix*.txt"}
	os.WriteFile(filepath.Join(fx.wt, "other.txt"), []byte("лишний\n"), 0o644)
	git.CommitAll(fx.wt, "лишний")
	fx.run.Save()
	fx.fake.add("review.codex", reviewed(nil, unasked("other.txt")), reviewed([]contract.Prev{{ID: "review.codex-r1-1", Status: "fixed"}}))
	fx.fake.add("review.opencode", approve(), reviewed(nil, unasked("other.txt")), reviewed([]contract.Prev{{ID: "review.opencode-r1-1", Status: "fixed"}}))
	fx.fake.add("writer", fixes("review.codex-r1-1", "review.opencode-r1-1"))

	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	calls := fx.fake.called("review.opencode")
	if len(calls) != 3 || !strings.Contains(calls[1].Prompt, "other.txt") {
		t.Fatalf("файл за границами без замечания возвращает вердикт на пересборку: %d вызовов, log %q", len(calls), fx.log)
	}
	if l := fx.ledger(); len(l) != 2 || fx.run.State.Status != "done" {
		t.Fatalf("реестр: %+v, статус %s", l, fx.run.State.Status)
	}
}

func TestScope(t *testing.T) {
	cases := []struct {
		file, pattern string
		want          bool
	}{
		{"api/x.go", "api/**", true},
		{"api/deep/x.go", "api/**", true},
		{"api/x.go", "api/", true},
		{"api/tags.go", "api/tags.go", true},
		{"api/tags.go", "api/*.go", true},
		{"api/deep/tags.go", "api/*.go", false},
		{"web/x.go", "api/**", false},
	}
	for _, c := range cases {
		if got := inScope(c.file, []string{c.pattern}); got != c.want {
			t.Errorf("inScope(%q, %q) = %v", c.file, c.pattern, got)
		}
	}
	if OutOfScope([]string{"a", "b"}, nil) != nil || len(OutOfScope([]string{"a", "b"}, []string{"a"})) != 1 {
		t.Errorf("OutOfScope")
	}
}

func TestLedgerTransitions(t *testing.T) {
	var l ledger
	l.add("review.codex", 1, blocker("x"))
	l.add("review.codex", 1, blocker("y"))
	if l[0].ID != "review.codex-r1-1" || l[1].ID != "review.codex-r1-2" {
		t.Fatalf("id: %s %s", l[0].ID, l[1].ID)
	}
	l.applyPrevious("review.opencode", []contract.Prev{{ID: l[0].ID, Status: "fixed"}}, 2) // чужое не трогаем
	l.applyReport(contract.Report{Fixes: []contract.Ref{{ID: l[0].ID}}}, 2)
	if l[0].State != "fixed" {
		t.Fatalf("fixed: %s", l[0].State)
	}
	l.applyPrevious("review.codex", []contract.Prev{{ID: l[0].ID, Status: "still_open"}}, 2)
	if l[0].State != "open" {
		t.Fatalf("still_open: %s", l[0].State)
	}
	l.applyReport(contract.Report{Declined: []contract.Declined{{ID: l[0].ID, Reason: "потому"}}}, 3)
	l.applyPrevious("review.codex", []contract.Prev{{ID: l[0].ID, Status: "explanation_accepted"}}, 3)
	if l[0].State != "accepted" {
		t.Fatalf("accepted: %s", l[0].State)
	}
	l.applyReport(contract.Report{Declined: []contract.Declined{{ID: l[1].ID, Reason: "первый отказ"}}}, 3)
	l.applyPrevious("review.codex", []contract.Prev{{ID: l[1].ID, Status: "still_disputed"}}, 3)
	if l[1].State != "disputed" {
		t.Fatalf("disputed: %s", l[1].State)
	}
	l.applyPrevious("review.codex", []contract.Prev{{ID: l[1].ID, Status: "still_disputed"}}, 4)
	if l[1].State != "disputed" {
		t.Fatalf("писарь не ответил на спор — ревьюер ничего не меняет: %s", l[1].State)
	}
	l.applyReport(contract.Report{Declined: []contract.Declined{{ID: l[1].ID, Reason: "второй отказ"}}}, 4)
	l.applyPrevious("review.codex", []contract.Prev{{ID: l[1].ID, Status: "still_disputed"}}, 4)
	if l[1].State != "escalated" {
		t.Fatalf("блокер после двух споров уходит человеку: %s", l[1].State)
	}
	l[1].Severity = "major"
	l[1].State, l[1].Streak = "open", 0
	l.applyReport(contract.Report{Declined: []contract.Declined{{ID: l[1].ID, Reason: "снова"}}}, 5)
	for i := 0; i < 2; i++ {
		l.applyPrevious("review.codex", []contract.Prev{{ID: l[1].ID, Status: "still_disputed"}}, 5)
		if l[1].State == "disputed" {
			l.applyReport(contract.Report{Declined: []contract.Declined{{ID: l[1].ID, Reason: "снова"}}}, 5)
		}
	}
	if l[1].State != "accepted" {
		t.Fatalf("не блокер после двух споров закрывается объяснением: %s", l[1].State)
	}
}
