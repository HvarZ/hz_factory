package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"gopkg.in/yaml.v3"
	hz "hz"
	"hz/internal/flows"
	"hz/internal/graph"
)

// Редактор записывает только конфигурацию. Запуска графа и публикации по HTTP нет.
func flowRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /flows", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, ui, "ui/flows.html")
	})
	mux.HandleFunc("GET /workers", func(w http.ResponseWriter, r *http.Request) {
		target := "/flows"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusFound)
	})
	mux.HandleFunc("GET /api/flows/prompts", func(w http.ResponseWriter, r *http.Request) {
		templates := map[string]string{}
		for _, path := range slices.Concat(graph.WorkerPrompts, []string{graph.WorkerContext}) {
			b, err := hz.FS.ReadFile(path)
			if err != nil {
				http.Error(w, "Не удалось загрузить промпты", 500)
				return
			}
			templates[path] = string(b)
		}
		respond(w, templates)
	})
	mux.HandleFunc("GET /api/flows", func(w http.ResponseWriter, r *http.Request) {
		docs, err := flows.List()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		// Доска и редактор используют один каталог.
		// Снимки старых запусков и пользовательские сценарии остаются доступны.
		docs = slices.DeleteFunc(docs, func(d flows.Document) bool {
			return d.Builtin && d.Name != "review-mr" && d.Name != "fix-and-review"
		})
		respond(w, docs)
	})
	for _, mode := range []string{"check", "save", "format"} {
		mux.HandleFunc("POST /api/flows/"+mode, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Hz-Editor") != "1" {
				http.Error(w, "Открой редактор на локальном адресе hz", 403)
				return
			}
			var body struct {
				YAML     string         `json:"yaml"`
				Data     map[string]any `json:"data"`
				Revision string         `json:"revision"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
				http.Error(w, "Неверный запрос редактора", 400)
				return
			}
			if body.Data != nil {
				b, err := yaml.Marshal(body.Data)
				if err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				body.YAML = string(b)
			}
			if mode == "format" {
				respond(w, map[string]string{"yaml": body.YAML})
				return
			}
			var d flows.Document
			var err error
			if mode == "save" {
				d, err = flows.Save(body.YAML, body.Revision)
			} else {
				d, err = flows.Decode(body.YAML)
			}
			if err != nil {
				code := 400
				if errors.Is(err, flows.ErrConflict) {
					code = 409
				}
				http.Error(w, err.Error(), code)
				return
			}
			respond(w, d)
		})
	}
}
