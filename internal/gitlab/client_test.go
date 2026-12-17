package gitlab

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"hz/internal/store"
)

type localAPI func(http.ResponseWriter, *http.Request)

func (f localAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	f(w, r)
	return w.Result(), nil
}

func TestFromMCP(t *testing.T) {
	const remote = "git@gitlab.example.org:team/api.git"
	const link = "https://gitlab.example.org/team/api/-/merge_requests/42"
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	path := filepath.Join(t.TempDir(), "mr.json")
	data := map[string]any{"iid": 42, "web_url": link, "target_branch": "main", "title": "Задача", "state": "opened", "sha": head,
		"diff_refs": store.MR{Base: base, Head: head, Start: base}}
	load := func() error {
		if err := store.WriteJSON(path, data); err != nil {
			t.Fatal(err)
		}
		_, err := FromMCP(remote, link+"?tab=changes", path)
		return err
	}
	if err := load(); err != nil {
		t.Fatal(err)
	}
	if _, err := FromMCP("git@gitlab.example.org:team/other.git", link, path); err == nil {
		t.Fatal("принят чужой проект")
	}
	for key, bad := range map[string]any{"iid": 7, "web_url": link + "0", "state": "merged", "sha": base, "diff_refs": nil} {
		old := data[key]
		data[key] = bad
		if load() == nil {
			t.Errorf("принято неверное поле %s", key)
		}
		data[key] = old
	}
}

func TestReviewVersion(t *testing.T) {
	site := "https://gitlab.example.org"
	c, err := newClient(site, "git@gitlab.example.org:team/api.git", "test-token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newClient(site, "https://wrong.example.org/api/repo.git", "test"); err == nil {
		t.Fatal("принят чужой origin")
	}
	if _, err := c.ReadMR(site + "/other/api/-/merge_requests/1"); err == nil {
		t.Fatal("принята чужая ссылка")
	}
	head := strings.Repeat("a", 40)
	base := strings.Repeat("b", 40)
	writes := 0
	c.http.Transport = localAPI(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "test-token" {
			t.Error("нет токена")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /1":
			fmt.Fprintf(w, `{"state":"opened","sha":%q,"diff_refs":{"head_sha":%q,"base_sha":%q,"start_sha":%q}}`, head, head, base, base)
		case "POST /1/discussions":
			var msg struct {
				Position struct {
					Line int    `json:"new_line"`
					Head string `json:"head_sha"`
				} `json:"position"`
			}
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil || msg.Position.Line != 12 || msg.Position.Head != head {
				t.Errorf("позиция %v %v", msg, err)
			}
			writes++
		case "POST ":
			fmt.Fprint(w, `{"web_url":"https://gitlab.example.org/team/api/-/merge_requests/2"}`)
			writes++
		default:
			t.Errorf("неожиданный адрес %s", r.URL)
		}
	})
	c.api = site
	info, err := c.ReadMR(site + "/team/api/-/merge_requests/1")
	if err != nil {
		t.Fatal(err)
	}
	item := store.Comment{File: "test.go", Line: 12, Body: "тест"}
	if err := c.Comment(info.MR, item); err != nil {
		t.Fatal(err)
	}
	head = strings.Repeat("c", 40)
	if err := c.Comment(info.MR, item); err == nil {
		t.Fatal("отправлен комментарий к устаревшему diff")
	}
	if link, err := c.Create("hz/task", "main", &store.Publication{Title: "Draft: тест"}); err != nil || link == "" || writes != 2 {
		t.Fatal(link, err, writes)
	}
}
