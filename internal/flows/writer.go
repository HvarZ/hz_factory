package flows

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"hz/internal/graph"
	"hz/internal/harness"
)

func writerPath() string { return filepath.Join(filepath.Dir(Dir()), "writer") }

func DefaultWriter() (harness.Connector, bool, error) {
	b, err := os.ReadFile(writerPath())
	if errors.Is(err, os.ErrNotExist) {
		c, _ := harness.Lookup("codex")
		return c, false, nil
	}
	if err != nil {
		return harness.Connector{}, false, err
	}
	c, err := harness.Lookup(strings.TrimSpace(string(b)))
	return c, true, err
}

func SetWriter(c harness.Connector) error {
	path := writerPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".writer-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(c.ID + "\n")
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Writer uses the frozen flow, including the original Codex default for old sources.
func Writer(g *graph.Graph) harness.Connector {
	id := "codex"
	for _, n := range g.Nodes {
		if n.Session == "persistent" {
			c, _ := harness.Lookup(n.Harness)
			return c
		}
	}
	if n := g.Nodes[g.Entries["review"]]; n != nil && n.Kind == "source" && n.Harness != "" {
		id = n.Harness
	}
	c, _ := harness.Lookup(id)
	return c
}
