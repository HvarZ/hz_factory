package web

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"hz/internal/flows"
)

func TestBoardCatalog(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := setup(t)
	var docs []flows.Document
	if err := json.Unmarshal([]byte(f.get(t, "/api/flows", 200)), &docs); err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].Name != "fix-and-review" || docs[1].Name != "review-mr" {
		t.Fatalf("ожидались два шаблона, получено %s", f.get(t, "/api/flows", 200))
	}
	for _, path := range []string{"/", "/runs/" + taskID, "/flows"} {
		html := f.get(t, path, 200)
		if strings.Contains(html, "rail-runs") || strings.Contains(html, "/workers") || !strings.Contains(html, ">Сценарии</a>") {
			t.Errorf("проверь боковое меню %s", path)
		}
	}
	for _, query := range []string{"", "?name=fix-and-review&node=review.astra"} {
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, httptest.NewRequest("GET", "http://"+host+"/workers"+query, nil))
		if w.Code != 302 || w.Header().Get("Location") != "/flows"+query {
			t.Errorf("переход по старой ссылке: %d %s", w.Code, w.Header().Get("Location"))
		}
	}
}

func TestFlowEditor(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := setup(t)
	for _, url := range []string{"/flows", "/flows?name=fix-and-review", "/nodes.js", "/flows.js", "/flows.css", "/api/flows"} {
		f.get(t, url, 200)
	}
	post := func(mode, origin string, doc any, want int) flows.Document {
		t.Helper()
		b, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "http://"+host+"/api/flows/"+mode, bytes.NewReader(b))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Hz-Editor", "1")
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: %d %s", mode, w.Code, w.Body)
		}
		var d flows.Document
		if w.Code == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	dev, err := flows.Read("develop")
	if err != nil {
		t.Fatal(err)
	}
	dev.Data["graph"] = "team"
	node := dev.Data["nodes"].(map[string]any)["review.codex"].(map[string]any)
	node["prompt_text"] = " "
	post("check", "http://"+host, map[string]any{"data": dev.Data}, 400)
	const body = "Проверь таймауты.\nПример {{.task}}"
	node["prompt_text"] = body
	src := map[string]any{"data": dev.Data}
	const origin = "http://" + host
	post("save", "", src, 403)
	post("save", "https://example.org", src, 403)
	check := post("check", origin, src, 200)
	if _, err := flows.Read("team"); err == nil {
		t.Fatal("проверка записала файл")
	}
	d := post("save", origin, src, 200)
	if d.Revision == "" || d.YAML != check.YAML {
		t.Fatal("сохранён другой граф")
	}
	saved, err := flows.Read("team")
	if err != nil {
		t.Fatal(err)
	}
	g, err := flows.Parse([]byte(saved.YAML))
	if err != nil {
		t.Fatal(err)
	}
	if text := g.Nodes["review.codex"].PromptText; text == nil || *text != body || g.Nodes["review.opencode"].PromptText != nil {
		t.Fatal("текст промпта должен измениться только у одного воркера")
	}
	post("save", origin, src, 409)
	d.Data["title"] = "Другая версия"
	post("save", origin, map[string]any{"revision": d.Revision, "data": d.Data}, 200)
	post("save", origin, d, 409)
	if body := f.get(t, "/api/flows", 200); !strings.Contains(body, "Другая версия") {
		t.Fatal("нет нового сценария")
	}
	for _, raw := range []string{"nodes: {t: null}", strings.Replace(d.YAML, "graph: team", "graph: ../bad", 1),
		strings.ReplaceAll(d.YAML, "max_rounds: 6", "max_rounds: -1"), d.YAML + "\n---\nextra: true"} {
		post("save", origin, map[string]any{"yaml": raw}, 400)
	}
}

func TestWorkerPromptTemplates(t *testing.T) {
	f := setup(t)
	var prompts map[string]string
	if err := json.Unmarshal([]byte(f.get(t, "/api/flows/prompts", 200)), &prompts); err != nil {
		t.Fatal(err)
	}
	context := prompts["prompts/review-custom.md"]
	if !strings.Contains(context, ".files") || !strings.Contains(context, ".schema") {
		t.Fatal("в общем шаблоне нужны файлы и схема")
	}
	for _, name := range []string{"review-code", "review-rules", "review-task"} {
		text := prompts["prompts/"+name+".md"]
		if strings.TrimSpace(text) == "" || strings.Contains(text, "{{") {
			t.Fatalf("ожидался текст задания без служебных полей в %s", name)
		}
	}
}
