// Package contract проверяет ответы агентов по схемам из docs/03-contract.md.
package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Compile читает и компилирует JSON-схему.
func Compile(schema []byte) (*jsonschema.Schema, error) {
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("schema.json", v); err != nil {
		return nil, err
	}
	return c.Compile("schema.json")
}

// Parse проверяет текст ответа по схеме и раскладывает его в v.
func Parse(s *jsonschema.Schema, text string, v any) error {
	text = Unfence(text)
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(text))
	if err != nil {
		return fmt.Errorf("response is not JSON: %w", err)
	}
	if err := s.Validate(doc); err != nil {
		return fmt.Errorf("response failed schema validation: %w", err)
	}
	return json.Unmarshal([]byte(text), v)
}

// Strict проверяет, что схема годится для строгого вывода OpenAI (codex --output-schema):
// у каждого объекта все свойства перечислены в required и запрещены лишние; необязательное выражается через null.
func Strict(schema []byte) error {
	var v any
	if err := json.Unmarshal(schema, &v); err != nil {
		return err
	}
	return strictWalk(v, "")
}

func strictWalk(node any, path string) error {
	switch n := node.(type) {
	case map[string]any:
		if props, ok := n["properties"].(map[string]any); ok && len(props) > 0 {
			name := path
			if name == "" {
				name = "root"
			}
			if extra, ok := n["additionalProperties"].(bool); !ok || extra {
				return fmt.Errorf("%s: expected additionalProperties: false", name)
			}
			req := map[string]bool{}
			if list, ok := n["required"].([]any); ok {
				for _, r := range list {
					if s, ok := r.(string); ok {
						req[s] = true
					}
				}
			}
			var missing []string
			for k := range props {
				if !req[k] {
					missing = append(missing, k)
				}
			}
			if len(missing) > 0 {
				sort.Strings(missing)
				return fmt.Errorf("%s: missing from required: %s", name, strings.Join(missing, ", "))
			}
		}
		for k, v := range n {
			if k == "required" || k == "enum" {
				continue
			}
			if err := strictWalk(v, path+"/"+k); err != nil {
				return err
			}
		}
	case []any:
		for _, v := range n {
			if err := strictWalk(v, path); err != nil {
				return err
			}
		}
	}
	return nil
}

// Unfence снимает блок разметки ```json … ```, если модель его добавила.
func Unfence(text string) string {
	s := strings.TrimSpace(text)
	if !strings.HasPrefix(s, "```") {
		return text
	}
	if i := strings.Index(s, "\n"); i > 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "```"))
}
