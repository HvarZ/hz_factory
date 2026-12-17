// Package flows хранит локальные сценарии. Один YAML используется в редакторе и при запуске.
package flows

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
	hz "hz"
	"hz/internal/graph"
)

// Legacy хранит исходный граф задач, созданных до записи снимков в state.json.
//
//go:embed legacy.yaml
var Legacy string

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
var mu sync.Mutex
var ErrConflict = errors.New("flow changed or name taken. Refresh the page or save a copy")

type Document struct {
	Name     string         `json:"name"`
	YAML     string         `json:"yaml"`
	Revision string         `json:"revision"`
	Builtin  bool           `json:"builtin"`
	Data     map[string]any `json:"data"`
	Error    string         `json:"error,omitempty"`
}

func Dir() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "hz", "flows")
}

func Parse(data []byte) (*graph.Graph, error) {
	if len(data) > 512<<10 {
		return nil, errors.New("flow exceeds 512 KiB")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("check the YAML: %w", err)
	}
	if err := dec.Decode(&doc); err != io.EOF {
		return nil, errors.New("expected a single YAML document")
	}
	g, err := graph.Load(data)
	if err != nil {
		return nil, err
	}
	if problems := g.Validate(hz.FS); len(problems) > 0 {
		return nil, problems[0]
	}
	if err := validate(g); err != nil {
		return nil, err
	}
	return g, nil
}

func validate(g *graph.Graph) error {
	if !nameRE.MatchString(g.Name) {
		return errors.New("flow names can only contain lowercase letters, digits, hyphens and underscores")
	}
	if g.Source != "" && g.Source != "local" && g.Source != "mr" {
		return errors.New("source must be local or mr")
	}
	if g.Entries["review"] == "" {
		return errors.New("set the starting node in entries.review")
	}
	if len(g.Nodes) > 80 || len(g.Edges) > 240 {
		return errors.New("a flow can have up to 80 nodes and 240 connections")
	}
	var triage, writer, publish string
	for _, id := range slices.Sorted(maps.Keys(g.Nodes)) {
		n := g.Nodes[id]
		if n.Timeout != "" {
			if d, err := time.ParseDuration(n.Timeout); err != nil || d <= 0 {
				return fmt.Errorf("%s: enter a positive timeout such as 15m", id)
			}
		}
		if g.Source == "mr" && (n.Kind == "command" || n.Kind == "gate" || n.Session == "persistent") {
			return fmt.Errorf("%s: MR reviews require read-only access", id)
		}
		if n.Session == "persistent" && n.Kind != "harness" {
			return fmt.Errorf("%s: only harness nodes support sessions", id)
		}
		switch n.Kind {
		case "triage":
			if triage != "" {
				return errors.New("a flow can have only one Decision node")
			}
			triage = id
			if n.MaxRounds < 0 || (n.Mode != "" && n.Mode != "collect" && n.Mode != "fix") {
				return errors.New("check the mode and cycle limit in the Decision node")
			}
			for _, v := range n.Blocking {
				if !slices.Contains([]string{"blocker", "major", "minor", "nit"}, v) {
					return fmt.Errorf("unknown severity %q", v)
				}
			}
		case "harness":
			if n.Harness != "codex" && n.Harness != "opencode" {
				return fmt.Errorf("%s: choose codex or opencode", id)
			}
			if n.Reasoning != "" && !slices.Contains([]string{"minimal", "low", "medium", "high", "xhigh"}, n.Reasoning) {
				return fmt.Errorf("%s: check the reasoning effort", id)
			}
			if n.Session == "persistent" {
				if writer != "" || n.Harness != "codex" || n.Output != "schemas/round.json" {
					return errors.New("only one Codex writer with the round.json schema is allowed")
				}
				writer = id
			} else if n.Permissions == "workspace-write" || n.Interactive || n.Output != "schemas/verdict.json" || n.MCP != "none" || n.Skills != "none" {
				return fmt.Errorf("%s: workers require read-only access, mcp and skills set to none, and schemas/verdict.json", id)
			}
		case "action":
			if publish != "" || (n.Uses == "gitlab.comments") != (g.Source == "mr") {
				return fmt.Errorf("%s: check the action and flow source", id)
			}
			publish = id
		}
	}
	if triage == "" || len(g.Into(triage)) == 0 {
		return errors.New("connect at least one worker to the Decision node")
	}
	entry := g.Entries["review"]
	if entry == triage || entry == writer {
		return errors.New("start the review with a snapshot, command, gate or worker")
	}
	for key, id := range g.Entries {
		if key != "review" && (key != "write" || writer != id) {
			return errors.New("only entries.review and entries.write for the writer are supported")
		}
	}
	collect := g.Nodes[triage].Mode == "collect"
	if publish != "" && g.Nodes[publish].Uses == "gitlab.draft" && collect {
		return errors.New("a draft MR requires fix mode")
	}
	for _, id := range slices.Sorted(maps.Keys(g.Nodes)) {
		n := g.Nodes[id]
		if n.Kind == "harness" && id != writer {
			feeds := false
			for _, e := range g.Into(triage) {
				if e.From == id {
					feeds = true
				}
			}
			if !feeds {
				return fmt.Errorf("connect worker %s to the Decision node", id)
			}
		}
	}
	for _, edge := range g.Edges {
		if len(edge.To) > 1 {
			for _, to := range edge.To {
				if g.Nodes[to].Kind != "harness" || to == writer {
					return errors.New("only workers can run in parallel")
				}
			}
		}
	}

	if !collect && writer == "" {
		return errors.New("choose Collect findings for flows without a writer")
	}
	for _, e := range g.Into(triage) {
		n := g.Nodes[e.From]
		if n == nil || n.Kind != "harness" || n.Session == "persistent" || e.When != "" {
			return errors.New("only unconditional connections from workers can lead to the Decision node")
		}
	}
	if publish != "" {
		if g.Nodes[triage].Comments {
			return errors.New("the Decision node already prepares comments. Remove the separate GitLab step")
		}
		in := g.Into(publish)
		if len(in) != 1 || in[0].From != triage || in[0].When != "done" || publish == g.Entries["review"] {
			return errors.New("publication requires a done connection from the Decision node")
		}
	}
	continuation := false
	seen := map[string]bool{}
	for _, e := range g.Edges {
		if e.From == "start" || e.From == publish {
			return fmt.Errorf("%s cannot have outgoing connections", e.From)
		}
		for _, to := range e.To {
			k := e.From + "|" + e.When + "|" + to
			if seen[k] {
				return fmt.Errorf("duplicate connection %s → %s", e.From, to)
			}
			seen[k] = true
			if e.From == triage {
				if e.When == "continue" && to == writer && !collect {
					continuation = true
				} else if e.When != "done" || to != publish {
					return errors.New("connect Decision to the writer on continue or to publication on done")
				}
			}
		}
	}
	if !collect && !continuation {
		return errors.New("connect Decision to the writer on continue")
	}
	return nil
}

func Decode(raw string) (Document, error) {
	g, err := Parse([]byte(raw))
	if err != nil {
		return Document{}, err
	}
	d := Document{Name: g.Name, YAML: raw, Revision: fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))}
	if err := yaml.Unmarshal([]byte(raw), &d.Data); err != nil {
		return Document{}, err
	}
	return d, nil
}

func Read(name string) (Document, error) {
	if !nameRE.MatchString(name) {
		return Document{}, errors.New("invalid flow name")
	}
	data, err := os.ReadFile(filepath.Join(Dir(), name+".yaml"))
	builtin := errors.Is(err, fs.ErrNotExist)
	if builtin {
		data, err = hz.FS.ReadFile("graphs/" + name + ".yaml")
		if err == nil {
			data, err = withWorkers(data)
		}
	}
	if err != nil {
		return Document{}, err
	}
	d, err := Decode(string(data))
	if err != nil {
		return Document{}, err
	}
	if d.Name != name {
		return Document{}, fmt.Errorf("graph must match the file name %s", name)
	}
	d.Builtin = builtin
	return d, nil
}

func List() ([]Document, error) {
	names := map[string]bool{}
	base, _ := hz.FS.ReadDir("graphs")
	local, err := os.ReadDir(Dir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range append(base, local...) {
		if name, ok := strings.CutSuffix(e.Name(), ".yaml"); ok && nameRE.MatchString(name) {
			names[name] = true
		}
	}
	var docs []Document
	for _, name := range slices.Sorted(maps.Keys(names)) {
		d, err := Read(name)
		if err != nil {
			d = Document{Name: name, Error: err.Error()}
		}
		docs = append(docs, d)
	}
	return docs, nil
}

func Save(raw, revision string) (Document, error) {
	d, err := Decode(raw)
	if err != nil {
		return Document{}, err
	}
	mu.Lock()
	defer mu.Unlock()
	old, err := Read(d.Name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Document{}, err
	}
	if old.Revision != revision {
		return Document{}, ErrConflict
	}
	if err := os.MkdirAll(Dir(), 0700); err != nil {
		return Document{}, err
	}
	f, err := os.CreateTemp(Dir(), ".flow-*")
	if err != nil {
		return Document{}, err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(raw)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return Document{}, err
	}
	return d, os.Rename(f.Name(), filepath.Join(Dir(), d.Name+".yaml"))
}
