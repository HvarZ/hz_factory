package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sync"
	"time"

	"hz/internal/flows"
	"hz/internal/harness"
)

type connectorStatus struct {
	harness.Connector
	Installed bool     `json:"installed"`
	Version   string   `json:"version"`
	Skill     string   `json:"skill"`
	Models    []string `json:"models"`
}

var cliVersion = regexp.MustCompile(`\b[vV]?(\d{1,6}\.\d{1,6}\.\d{1,6})\b`)

func inspectConnector(ctx context.Context, c harness.Connector) connectorStatus {
	info := connectorStatus{Connector: c, Skill: "Missing"}
	if data, err := os.ReadFile(c.SkillPath()); err == nil {
		info.Skill = "Custom or outdated"
		if want, err := c.Instructions(); err == nil && bytes.Equal(data, want) {
			info.Skill = "Installed"
		}
	} else if !os.IsNotExist(err) {
		info.Skill = "Unreadable"
	}
	bin, err := c.Binary()
	if err != nil {
		return info
	}
	info.Installed = true
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	if b, err := cmd.Output(); err == nil {
		if m := cliVersion.FindSubmatch(b); m != nil {
			info.Version = string(m[1])
		}
	}
	return info
}

func connectorRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /connectors", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, ui, "ui/connectors.html")
	})
	// The board and flow editor only need metadata, never execute installed CLIs here.
	mux.HandleFunc("GET /registry.js", func(w http.ResponseWriter, r *http.Request) {
		writer, _, err := flows.DefaultWriter()
		if err != nil {
			writer, _ = harness.Lookup("codex")
		}
		w.Header().Set("Content-Type", "application/javascript")
		w.Write([]byte("const connectorRegistry = "))
		json.NewEncoder(w).Encode(map[string]any{"writer": writer.ID, "items": harness.Connectors})
	})
	mux.HandleFunc("GET /api/connectors", func(w http.ResponseWriter, r *http.Request) {
		items := make([]connectorStatus, len(harness.Connectors))
		var wg sync.WaitGroup
		for i, c := range harness.Connectors {
			wg.Go(func() { items[i] = inspectConnector(r.Context(), c) })
		}
		wg.Wait()
		docs, err := flows.List()
		if err != nil {
			http.Error(w, "Could not read flows", 500)
			return
		}
		for _, doc := range docs {
			if doc.Error != "" {
				continue
			}
			g, err := flows.Parse([]byte(doc.YAML))
			if err != nil {
				continue
			}
			for _, n := range g.Nodes {
				if n.Kind != "harness" || n.Session == "persistent" {
					continue
				}
				for i := range items {
					item := &items[i]
					model := n.Model
					if model == "" {
						model = "CLI default"
					}
					if item.ID == n.Harness && !slices.Contains(item.Models, model) {
						item.Models = append(item.Models, model)
					}
				}
			}
		}
		for _, item := range items {
			slices.Sort(item.Models)
		}
		respond(w, items)
	})
}
