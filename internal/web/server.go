// Package web показывает состояние задач в локальных репозиториях. Редактор сохраняет локальные сценарии.
package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"hz/internal/store"
)

//go:embed ui
var ui embed.FS

// Repository описывает один проект. У недоступного проекта Root равен nil.
type Repository struct {
	Name  string
	Label string
	Root  *os.Root
}

type server struct{ repos func() []Repository }

func (s server) lookup(name string) *Repository {
	repos := s.repos()
	for i := range repos {
		if repos[i].Name == name && repos[i].Root != nil {
			return &repos[i]
		}
	}
	return nil
}

// Handler обслуживает только локальный адрес, на котором запущен hz serve.
func Handler(repos func() []Repository, addr string) http.Handler {
	s := server{repos}
	mux := http.NewServeMux()
	flowRoutes(mux)
	connectorRoutes(mux)
	style, _ := fs.Sub(ui, "ui/static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(style)))
	for _, asset := range []string{"ui.css", "ui.js", "graph.css", "graph.js", "live.css", "live.js", "flows.css", "nodes.js", "flows.js", "guide.css", "guide.js", "connectors.js", "connectors.css"} {
		mux.HandleFunc("GET /"+asset, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, ui, "ui/"+asset)
		})
	}
	page := func(w http.ResponseWriter, r *http.Request) {
		if id := r.PathValue("id"); id != "" && (!store.ValidID(id) || s.lookup(r.PathValue("repo")) == nil) {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, ui, "ui/page.html")
	}
	mux.HandleFunc("GET /{$}", page)
	mux.HandleFunc("GET /guide", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, ui, "ui/guide.html")
	})
	mux.HandleFunc("GET /api/runs", s.list)
	for _, prefix := range []string{"", "/repos/{repo}"} {
		path := prefix + "/runs/{id}"
		mux.HandleFunc("GET "+path, page)
		mux.HandleFunc("GET /api"+path, s.withRun(detail))
		mux.HandleFunc("GET /api"+path+"/events", s.withRun(journal))
		mux.HandleFunc("GET /api"+path+"/steps/{step}/{kind}", s.withRun(artifact))
	}
	mux.HandleFunc("GET /api/stream", s.stream)
	_, port, _ := net.SplitHostPort(addr)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.Host != addr && r.Host != "localhost:"+port {
			http.Error(w, "Local access only", 403)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host ||
				r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				http.Error(w, "Cross-site request blocked", 403)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

// SSE сообщает только об изменениях. При переподключении клиент заново получает
// актуальные снимки, даже если во время обрыва завершилось несколько шагов.
func (s server) stream(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("run")
	name := r.URL.Query().Get("repo")
	if (id != "" || name != "") && (!store.ValidID(id) || s.lookup(name) == nil) {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var prev version
	for i := 0; ; i++ {
		v := s.version(name, id)
		if i == 0 || v != prev || i%15 == 0 {
			rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if i == 0 || v != prev {
				fmt.Fprintf(w, "data: {\"board\":%t,\"detail\":%t,\"feed\":%t}\n\n", i == 0 || prev.board != v.board, i == 0 || prev.detail != v.detail, i == 0 || prev.feed != v.feed)
			} else {
				fmt.Fprint(w, ": keepalive\n\n")
			}
			if rc.Flush() != nil {
				return
			}
			rc.SetWriteDeadline(time.Time{})
			prev = v
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

type run struct {
	repo  Repository
	dir   *os.Root
	state store.State
}

func (s server) withRun(next func(http.ResponseWriter, *http.Request, run)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repo := s.lookup(r.PathValue("repo"))
		if repo == nil {
			http.NotFound(w, r)
			return
		}
		item, err := repo.open(r.PathValue("id"))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				http.Error(w, "Task not found", 404)
			} else {
				http.Error(w, "Could not read task state", 500)
			}
			return
		}
		defer item.dir.Close()
		next(w, r, item)
	}
}
