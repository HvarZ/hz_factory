package flows

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type worker struct {
	Harness   string `yaml:"harness"`
	Model     string `yaml:"model"`
	Reasoning string `yaml:"reasoning"`
}

// Настройки по роли применяются только к шаблонам до валидации и сохранения снимка.
// Локальный граф и уже запущенная задача содержат собственные настройки.
func withWorkers(data []byte) ([]byte, error) {
	c, _, err := DefaultWriter()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(filepath.Dir(Dir()), "workers.yaml")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if c.ID == "codex" {
			return data, nil
		}
		b, err = []byte("{}"), nil
	}
	if err != nil {
		return nil, err
	}
	var roles struct {
		Code  worker `yaml:"code"`
		Task  worker `yaml:"task"`
		Rules worker `yaml:"rules"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&roles); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := dec.Decode(new(yaml.Node)); err != io.EOF {
		return nil, fmt.Errorf("%s: expected a single YAML document", path)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	nodes, _ := doc["nodes"].(map[string]any)
	for id, node := range nodes {
		n, ok := node.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid template for node %s", id)
		}
		if n["kind"] == "source" || n["session"] == "persistent" {
			n["harness"] = c.ID
			continue
		}
		var w worker
		switch id {
		case "review.code":
			w = roles.Code
		case "review.task":
			w = roles.Task
		case "review.rules":
			w = roles.Rules
		default:
			continue
		}
		n["harness"] = c.ID
		if w.Harness != "" {
			n["harness"] = w.Harness
		}
		if w.Model != "" {
			if strings.HasPrefix(w.Model, "-") || strings.TrimSpace(w.Model) != w.Model {
				return nil, fmt.Errorf("%s: check the model name", path)
			}
			n["model"] = w.Model
		}
		if w.Reasoning != "" {
			n["reasoning"] = w.Reasoning
		}
	}
	return yaml.Marshal(doc)
}
