package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hz/internal/asks"
	"hz/internal/events"
	"hz/internal/runner"
	"hz/internal/store"
)

const (
	host     = "127.0.0.1:8080"
	taskID   = "20261214-0950-sup-123"
	endpoint = "/api/runs/" + taskID
)

type fixture struct {
	repo    *os.Root
	handler http.Handler
	task    *store.Run
}

func fixed(repos ...Repository) func() []Repository {
	return func() []Repository { return repos }
}

func setup(t *testing.T) fixture {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return fixture{repo: root, handler: Handler(fixed(Repository{Root: root}), host)}
}
func (f *fixture) create(t *testing.T) {
	t.Helper()
	r, err := store.Create(f.repo.Name(), taskID, "SUP-123", "main", "abc", "hz/"+taskID, "/tmp/wt", store.Packet{Task: "SUP-123\n\nПоиск по тегам"})
	if err != nil {
		t.Fatal(err)
	}
	r.State.SessionID = "private-session"
	r.State.Status = "review"
	for _, node := range []string{"review.codex", "review.opencode"} {
		step := store.Step{Dir: "nodes/" + node + "/r1-1", Node: node, Round: 1, Status: "running", Started: time.Now()}
		if err := os.MkdirAll(r.Path(step.Dir, "in"), 0755); err != nil {
			t.Fatal(err)
		}
		r.State.Steps = append(r.State.Steps, step)
	}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	f.task = r
}
func (f fixture) get(t *testing.T, path string, want int) string {
	t.Helper()
	req := httptest.NewRequest("GET", "http://"+host+path, nil)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s: статус %d вместо %d, %s", path, w.Code, want, w.Body.String())
	}
	return w.Body.String()
}

func TestLocalFonts(t *testing.T) {
	f := setup(t)
	for _, script := range []string{"latin", "cyrillic"} {
		path := "/static/fonts/fira-code/fira-code-" + script + "-wght-normal.woff2"
		if !strings.HasPrefix(f.get(t, path, 200), "wOF2") {
			t.Errorf("%s: ожидался шрифт WOFF2", path)
		}
	}
}

func TestEnglishDashboardAndGuide(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/", "/flows", "/guide?flow=review-mr&step=3"} {
		html := f.get(t, path, http.StatusOK)
		if !strings.Contains(html, `lang="en"`) || !strings.Contains(html, `href="/guide"`) {
			t.Errorf("%s: missing English page or guide link", path)
		}
	}
	for _, path := range []string{"/guide.js", "/guide.css"} {
		if f.get(t, path, http.StatusOK) == "" {
			t.Errorf("%s is empty", path)
		}
	}
}

func TestInteractiveSessionRedaction(t *testing.T) {
	f := setup(t)
	f.create(t)
	for _, prefix := range []string{"session ", "сессия "} {
		f.task.State.Steps = []store.Step{{Node: "writer", Mode: "interactive", Status: "ok", Summary: prefix + "private-session", Note: "private-session"}}
		if err := f.task.Save(); err != nil {
			t.Fatal(err)
		}
		body := f.get(t, endpoint, http.StatusOK)
		if strings.Contains(body, "private-session") || !strings.Contains(body, "Session ended") {
			t.Errorf("failed to redact interactive session with prefix %q", prefix)
		}
	}
}

func TestBoardAndDetail(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/", "/runs/" + taskID, "/ui.js", "/ui.css", "/graph.js", "/graph.css", "/live.js", "/live.css", "/static/app.css", "/static/workspace.css", "/static/fonts/fira-code/LICENSE.txt"} {
		if body := f.get(t, path, 200); body == "" || strings.Contains(body, "static/data.js") {
			t.Fatal(path)
		}
	}
	if board := f.get(t, "/api/runs", 200); !strings.Contains(board, `"runs":[]`) {
		t.Fatal(board)
	}
	f.get(t, endpoint, 404)
	f.create(t)
	if err := store.WriteJSON(f.task.Path("ledger.json"), []runner.Remark{{State: "open", Title: "Не работает фильтр"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteJSON(f.task.Path("asks.json"), asks.Queue{Asks: []asks.Ask{{State: "open", Text: "Продолжить?"}}}); err != nil {
		t.Fatal(err)
	}
	var board struct{ Runs []summary }
	if err := json.Unmarshal([]byte(f.get(t, "/api/runs", 200)), &board); err != nil {
		t.Fatal(err)
	}
	if len(board.Runs) != 1 || board.Runs[0].Description != "Поиск по тегам" || len(board.Runs[0].Active) != 2 {
		t.Fatal(board)
	}
	detail := f.get(t, endpoint, 200)
	if !strings.Contains(detail, "Не работает фильтр") || !strings.Contains(detail, "Продолжить?") || strings.Contains(detail, "private-session") {
		t.Fatal(detail)
	}
	if err := os.WriteFile(f.task.Path("ledger.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.get(t, endpoint, 200), "ledger.json") {
		t.Fatal("нет предупреждения о повреждённом реестре")
	}
}

func TestManualFinishOnBoard(t *testing.T) {
	f := setup(t)
	f.create(t)
	f.task.State.Steps = nil
	f.task.State.Status, f.task.State.Outcome = "taken", "exhausted"
	if err := f.task.Save(); err != nil {
		t.Fatal(err)
	}
	for _, outcome := range []string{"exhausted", "manual"} {
		if outcome == "manual" {
			f.task.State.Status, f.task.State.Outcome = "done", "manual"
			if err := f.task.Save(); err != nil {
				t.Fatal(err)
			}
		}
		for _, path := range []string{"/api/runs", endpoint} {
			if !strings.Contains(f.get(t, path, 200), `"outcome":"`+outcome+`"`) {
				t.Fatalf("%s: нет исхода %s", path, outcome)
			}
		}
	}
}

func TestEventsAndVersions(t *testing.T) {
	f := setup(t)
	f.create(t)
	s := server{fixed(Repository{Root: f.repo})}
	before := s.version("", taskID)
	for i, step := range f.task.State.Steps {
		path := f.task.Path(step.Dir, "events.jsonl")
		ev := events.Event{Seq: 1, Ts: time.Unix(int64(5-i), 0), Kind: "message", Text: step.Node, Argv: []string{"secret"}, SessionID: "secret"}
		data, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, []byte("\n{\"kind\":")...), 0600); err != nil {
			t.Fatal(err)
		}
	}
	after := s.version("", taskID)
	if before.feed == after.feed || before.board != after.board {
		t.Fatal("обновление журнала не отделено от доски")
	}
	body := f.get(t, endpoint+"/events", 200)
	var feed struct {
		Events  []entry
		Skipped int
	}
	if err := json.Unmarshal([]byte(body), &feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.Events) != 2 || feed.Skipped != 0 || feed.Events[0].Step != 1 || strings.Contains(body, "secret") {
		t.Fatal(body)
	}
	if body := f.get(t, endpoint+"/events?step=0", 200); strings.Contains(body, "opencode") || !strings.Contains(body, "codex") {
		t.Fatal(body)
	}
	f.get(t, endpoint+"/events?step=-1", 404)
	f.task.State.Status = "done"
	if err := f.task.Save(); err != nil {
		t.Fatal(err)
	}
	if v := s.version("", taskID); v.board == after.board || v.detail == after.detail {
		t.Fatal("статус не обновился")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := httptest.NewRequestWithContext(ctx, "GET", "http://"+host+"/api/stream?run="+taskID, nil)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	if w.Header().Get("Content-Type") != "text/event-stream" || !strings.HasPrefix(w.Body.String(), `data: {"board":true,"detail":true,"feed":true}`) {
		t.Fatal(w.Body.String())
	}
}

func TestPatchAndReadOnlyRoutes(t *testing.T) {
	f := setup(t)
	f.create(t)
	step := f.task.State.Steps[0]
	path := f.task.Path(step.Dir, "in", "diff.patch")
	if err := os.WriteFile(path, []byte("+правка"), 0600); err != nil {
		t.Fatal(err)
	}
	if body := f.get(t, endpoint+"/steps/0/diff", 200); !strings.Contains(body, "+правка") {
		t.Fatal(body)
	}
	if body := f.get(t, endpoint, 200); !strings.Contains(body, `"diffs":[0]`) {
		t.Fatal(body)
	}
	f.get(t, endpoint+"/steps/0/delta", 204)
	f.get(t, endpoint+"/steps/0/raw.jsonl", 404)
	f.get(t, "/static/data.js", 404)
	f.get(t, "/api/runs/invalid", 404)
	f.get(t, "/runs/"+taskID+"/state.json", 404)
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, httptest.NewRequest(method, "http://"+host+endpoint, nil))
		if w.Code != 405 {
			t.Fatalf("%s: %d", method, w.Code)
		}
	}
	for _, addr := range []string{host, "example.org:8080"} {
		req := httptest.NewRequest("GET", "http://"+addr+endpoint, nil)
		if addr == host {
			req.Header.Set("Origin", "https://example.org")
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, f.task.Path(step.Dir, "prompt.md")); err != nil {
		t.Fatal(err)
	}
	f.get(t, endpoint+"/steps/0/prompt", 500)
	f.task.State.Steps[0].Dir = "../other"
	if err := f.task.Save(); err != nil {
		t.Fatal(err)
	}
	f.get(t, endpoint+"/steps/0/diff", 404)
}

func TestSameIDInTwoRepositories(t *testing.T) {
	a, b := setup(t), setup(t)
	a.create(t)
	b.create(t)
	s := server{fixed(Repository{Name: "api", Root: a.repo}, Repository{Name: "web", Root: b.repo}, Repository{Name: "offline"})}
	f := fixture{handler: Handler(s.repos, host)}
	beforeA, beforeB := s.version("api", taskID), s.version("web", taskID)
	b.task.State.Packet.Task = "SUP-123\n\nНастройки панели"
	b.task.State.Repo = "unexpected"
	if err := b.task.Save(); err != nil {
		t.Fatal(err)
	}
	dir := b.task.State.Steps[0].Dir
	for path, body := range map[string]string{"in/diff.patch": "+panel", "events.jsonl": "{\"kind\":\"message\",\"text\":\"panel\"}\n"} {
		if err := os.WriteFile(b.task.Path(dir, path), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	afterA, afterB := s.version("api", taskID), s.version("web", taskID)
	if beforeA.board == afterA.board || afterA.board != afterB.board || beforeA.detail != afterA.detail ||
		beforeA.feed != afterA.feed || beforeB.detail == afterB.detail || beforeB.feed == afterB.feed {
		t.Fatal("уведомления разных проектов смешались")
	}
	var board struct {
		Runs     []summary
		Warnings []string
	}
	if err := json.Unmarshal([]byte(f.get(t, "/api/runs", 200)), &board); err != nil {
		t.Fatal(err)
	}
	if len(board.Runs) != 2 || board.Runs[0].Repo == board.Runs[1].Repo || len(board.Warnings) != 1 || !strings.Contains(board.Warnings[0], "offline") {
		t.Fatal(board)
	}
	for _, name := range []string{"web", "api"} {
		page := "/repos/" + name + "/runs/" + taskID
		f.get(t, page, 200)
		api := "/api" + page
		var data struct{ Command string }
		body := f.get(t, api, 200)
		if err := json.Unmarshal([]byte(body), &data); err != nil {
			t.Fatal(err)
		}
		second := name == "web"
		if strings.Contains(data.Command, b.repo.Name()) != second || strings.Contains(data.Command, "unexpected") ||
			strings.Contains(body, "Настройки панели") != second || strings.Contains(f.get(t, api+"/events", 200), "panel") != second {
			t.Fatal(body)
		}
		if second {
			if !strings.Contains(f.get(t, api+"/steps/0/diff", 200), "+panel") {
				t.Fatal("нет патча второго проекта")
			}
		} else {
			f.get(t, api+"/steps/0/diff", 204)
		}
	}
	for _, path := range []string{endpoint, "/runs/" + taskID, "/repos/other/runs/" + taskID, "/api/repos/offline/runs/" + taskID,
		"/api/repos/%2e%2e%2fweb/runs/" + taskID, "/api/stream?run=" + taskID, "/api/stream?repo=missing&run=" + taskID} {
		f.get(t, path, 404)
	}
}

func TestJournalFiltersBeforeLimit(t *testing.T) {
	f := setup(t)
	f.create(t)
	for i, step := range f.task.State.Steps {
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		write := func(ev events.Event) {
			if err := enc.Encode(ev); err != nil {
				t.Fatal(err)
			}
		}
		write(events.Event{Kind: "error", Message: "сбой", SessionID: "private"})
		if i == 0 {
			write(events.Event{Kind: "tool", Status: "error", Title: "проверка"})
			write(events.Event{Kind: "done", OK: false})
		}
		write(events.Event{Kind: "done", OK: true})
		for range 300 {
			write(events.Event{Kind: "usage"})
		}
		if err := os.WriteFile(f.task.Path(step.Dir, "events.jsonl"), []byte(buf.String()), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for query, count := range map[string]int{"errors=1": 4, "errors=1&step=0": 3, "errors=1&step=1": 1} {
		var log struct {
			Events    []entry
			Truncated bool
		}
		body := f.get(t, endpoint+"/events?"+query, 200)
		if err := json.Unmarshal([]byte(body), &log); err != nil || len(log.Events) != count || log.Truncated || strings.Contains(body, "private") {
			t.Fatalf("%s: %s", query, body)
		}
	}
}

func TestTaskGraphAndPendingWriter(t *testing.T) {
	f := setup(t)
	f.create(t)
	st := &f.task.State
	st.Status, st.PendingWriter = "waiting", "writer"
	if err := f.task.Save(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.get(t, "/api/runs", 200), `"pending_writer":"writer"`) {
		t.Fatal("потерян статус ожидания writer")
	}
	if !strings.Contains(f.get(t, endpoint, 200), `"graph":"fix-and-review"`) {
		t.Fatal("нет графа для старого запуска")
	}
	st.FlowYAML = "graph: old-version\nnodes: {test: {kind: gate}}\nedges: []"
	if err := f.task.Save(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.get(t, endpoint, 200), `"graph":"old-version"`) {
		t.Fatal("граф запуска заменён текущей версией")
	}
}
