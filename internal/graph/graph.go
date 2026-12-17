// Package graph загружает определение графа и проверяет его.
package graph

import (
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"hz/internal/contract"
)

// Targets — приёмник ребра: один узел или список для параллельного запуска.
type Targets []string

func (t *Targets) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		*t = Targets{value.Value}
	case yaml.SequenceNode:
		var xs []string
		if err := value.Decode(&xs); err != nil {
			return err
		}
		*t = xs
	default:
		return fmt.Errorf("строка %d: to должен быть именем узла или списком", value.Line)
	}
	return nil
}

type Edge struct {
	From  string  `yaml:"from"`
	To    Targets `yaml:"to"`
	When  string  `yaml:"when"`
	Guard struct {
		Max int `yaml:"max"`
	} `yaml:"guard"`
	Line int
}

func (e *Edge) UnmarshalYAML(value *yaml.Node) error {
	type plain Edge
	var p plain
	if err := value.Decode(&p); err != nil {
		return err
	}
	*e = Edge(p)
	e.Line = value.Line
	return nil
}

// Key отличает ребро от других: откуда, куда и с каким условием.
func (e Edge) Key() string {
	s := e.From + ">" + strings.Join(e.To, ",")
	if e.When != "" {
		s += ":" + e.When
	}
	return s
}

const WorkerContext = "prompts/review-custom.md"

var WorkerPrompts = []string{"prompts/review-task.md", "prompts/review-code.md", "prompts/review-rules.md"}

type Node struct {
	PromptText   *string `yaml:"prompt_text"`
	Instructions string  `yaml:"instructions"`
	Reasoning    string  `yaml:"reasoning"`
	Uses         string  `yaml:"uses"`
	Mode         string  `yaml:"mode"`

	Kind        string   `yaml:"kind"` // harness | gate | command | triage
	Preset      string   `yaml:"preset"`
	Harness     string   `yaml:"harness"`
	Prompt      string   `yaml:"prompt"`
	Interactive bool     `yaml:"interactive"`
	Model       string   `yaml:"model"`
	Permissions string   `yaml:"permissions"` // read-only | workspace-write
	Session     string   `yaml:"session"`     // fresh | persistent
	Skill       string   `yaml:"skill"`
	Output      string   `yaml:"output"`
	MCP         string   `yaml:"mcp"`    // default | none
	Skills      string   `yaml:"skills"` // default | none
	Timeout     string   `yaml:"timeout"`
	Extra       []string `yaml:"extra"`
	Run         string   `yaml:"run"`
	Blocking    []string `yaml:"blocking"`
	Comments    bool     `yaml:"comments"`
	MaxRounds   int      `yaml:"max_rounds"`
}

type Graph struct {
	Layout      map[string][2]int         `yaml:"layout"`
	Source      string                    `yaml:"source"`
	Version     int                       `yaml:"version"`
	Schema      string                    `yaml:"$schema"`
	Name        string                    `yaml:"graph"`
	Title       string                    `yaml:"title"`
	Entries     map[string]string         `yaml:"entries"`
	Presets     map[string]map[string]any `yaml:"presets"`
	Nodes       map[string]*Node          `yaml:"nodes"`
	Edges       []Edge                    `yaml:"edges"`
	lines       map[string]int
	preset      map[string]string
	keyProblems []Problem
}

// Problem — ошибка в файле графа с номером строки.
type Problem struct {
	Line int
	Msg  string
}

func (p Problem) String() string {
	if p.Line > 0 {
		return fmt.Sprintf("строка %d: %s", p.Line, p.Msg)
	}
	return p.Msg
}

func (p Problem) Error() string { return p.String() }

var nameRe = regexp.MustCompile(`^[a-z0-9_.-]+$`)

// results перечисляет, чем может закончиться узел каждого вида.
var results = map[string][]string{
	"harness": {"ok", "error"},
	"gate":    {"pass", "fail"},
	"command": {"pass", "fail"},
	"triage":  {"continue", "done"},
	"action":  {"ok"}, "source": {"ok"},
}

func pair(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// applyPreset подкладывает под узел ключи пресета, которых у узла нет; ключи узла побеждают.
func applyPreset(n, presets *yaml.Node) (string, bool) {
	if n.Kind != yaml.MappingNode {
		return "", false
	}
	var preset *yaml.Node
	name := ""
	rest := make([]*yaml.Node, 0, len(n.Content)+6)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Value == "preset" {
			name, preset = v.Value, pair(presets, v.Value)
			continue
		}
		rest = append(rest, k, v)
	}
	if name == "" {
		return "", false
	}
	if preset == nil || preset.Kind != yaml.MappingNode {
		return name, false
	}
	own := map[string]bool{}
	for i := 0; i < len(rest); i += 2 {
		own[rest[i].Value] = true
	}
	for i := 0; i+1 < len(preset.Content); i += 2 {
		if k := preset.Content[i].Value; !own[k] {
			rest = append(rest, preset.Content[i], preset.Content[i+1])
		}
	}
	n.Content = rest
	return name, true
}

// keysOf собирает имена ключей структуры по yaml-тегам.
func keysOf(v any) map[string]bool {
	t := reflect.TypeOf(v)
	out := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		if tag, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ","); tag != "" && tag != "-" {
			out[tag] = true
		}
	}
	return out
}

var (
	graphKeys = keysOf(Graph{})
	nodeKeys  = keysOf(Node{})
	edgeKeys  = keysOf(Edge{})
)

func checkKeys(m *yaml.Node, known map[string]bool, ps *[]Problem) {
	if m == nil || m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if k := m.Content[i]; !known[k.Value] {
			*ps = append(*ps, Problem{k.Line, fmt.Sprintf("неизвестный ключ %q", k.Value)})
		}
	}
}

// Load читает граф, раскладывает пресеты и замечает неизвестные ключи.
func Load(data []byte) (*Graph, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, errors.New("пустой файл графа")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("граф должен быть отображением")
	}
	g := &Graph{lines: map[string]int{}, preset: map[string]string{}}
	var ps []Problem
	checkKeys(root, graphKeys, &ps)
	presets, nodes, edges := pair(root, "presets"), pair(root, "nodes"), pair(root, "edges")
	if presets != nil && presets.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(presets.Content); i += 2 {
			checkKeys(presets.Content[i+1], nodeKeys, &ps)
		}
	}
	missing := map[string]bool{}
	if nodes != nil && nodes.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(nodes.Content); i += 2 {
			name, n := nodes.Content[i], nodes.Content[i+1]
			g.lines[name.Value] = n.Line
			checkKeys(n, nodeKeys, &ps)
			if p, ok := applyPreset(n, presets); p != "" {
				g.preset[name.Value] = p
				missing[name.Value] = !ok
			}
		}
	}
	if edges != nil && edges.Kind == yaml.SequenceNode {
		for _, e := range edges.Content {
			checkKeys(e, edgeKeys, &ps)
			checkKeys(pair(e, "guard"), map[string]bool{"max": true}, &ps)
		}
	}
	if err := doc.Decode(g); err != nil {
		return nil, err
	}
	for name := range missing {
		if missing[name] {
			ps = append(ps, Problem{g.lines[name], fmt.Sprintf("%s: пресет %q не существует", name, g.preset[name])})
		}
	}
	for name, p := range g.preset {
		if n := g.Nodes[name]; n != nil {
			n.Preset = p
		}
	}
	g.keyProblems = ps
	return g, nil
}

// Into возвращает входящие рёбра узла, в порядке файла.
func (g *Graph) Into(node string) []*Edge {
	var out []*Edge
	for i := range g.Edges {
		for _, to := range g.Edges[i].To {
			if to == node {
				out = append(out, &g.Edges[i])
				break
			}
		}
	}
	return out
}

func has(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}

func reachable(adj map[string][]string, roots []string) map[string]bool {
	seen := map[string]bool{}
	var walk func(string)
	walk = func(n string) {
		if seen[n] {
			return
		}
		seen[n] = true
		for _, m := range adj[n] {
			walk(m)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return seen
}

// cycle ищет цикл в подграфе и возвращает его узлы.
func cycle(adj map[string][]string) []string {
	const (
		white, grey, black = 0, 1, 2
	)
	color := map[string]int{}
	var stack []string
	var visit func(string) []string
	visit = func(n string) []string {
		color[n] = grey
		stack = append(stack, n)
		for _, m := range adj[n] {
			if color[m] == grey {
				for i := len(stack) - 1; i >= 0; i-- {
					if stack[i] == m {
						return append([]string(nil), stack[i:]...)
					}
				}
			}
			if color[m] == white {
				if c := visit(m); c != nil {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[n] = black
		return nil
	}
	names := make([]string, 0, len(adj))
	for n := range adj {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if color[n] == white {
			if c := visit(n); c != nil {
				return c
			}
		}
	}
	return nil
}

// Validate проверяет граф по правилам из docs/02-graph-format.md.
func (g *Graph) Validate(assets fs.FS) []Problem {
	ps := append([]Problem(nil), g.keyProblems...)
	bad := func(line int, format string, a ...any) { ps = append(ps, Problem{line, fmt.Sprintf(format, a...)}) }

	if g.Version != 1 {
		bad(0, "version: ожидается 1, получено %d", g.Version)
	}
	if !nameRe.MatchString(g.Name) {
		bad(0, "graph: имя должно соответствовать [a-z0-9-]+")
	}
	if len(g.Nodes) == 0 {
		bad(0, "nodes: нет ни одного узла")
		return ps
	}

	for _, name := range sortedKeys(g.Nodes) {
		n, line := g.Nodes[name], g.lines[name]
		if n == nil {
			bad(line, "%s: пустой узел", name)
			continue
		}
		if !nameRe.MatchString(name) || name == "." || name == ".." || name == "start" {
			bad(line, "имя узла %q должно соответствовать [a-z0-9_.-]+", name)
		}
		if n.Comments && (g.Source != "mr" || n.Kind != "triage" || n.Mode != "collect") {
			bad(line, "%s: comments доступно только в узле «Решение» при сборе замечаний к MR", name)
		}
		if n.PromptText != nil {
			if n.Kind != "harness" || n.Session == "persistent" || !slices.Contains(WorkerPrompts, n.Prompt) {
				bad(line, "%s: prompt_text доступен только для встроенного задания воркера", name)
			} else if strings.TrimSpace(*n.PromptText) == "" {
				bad(line, "%s: введи текст промпта или верни исходный", name)
			}
		}
		switch n.Kind {
		case "harness":
			if n.Harness == "" {
				bad(line, "%s: не задан harness", name)
			}
			if n.Prompt == "" {
				bad(line, "%s: не задан prompt", name)
			}
			if n.Permissions != "" && n.Permissions != "read-only" && n.Permissions != "workspace-write" {
				bad(line, "%s: permissions %q: ожидается read-only или workspace-write", name, n.Permissions)
			}
		case "command":
			if n.Run == "" {
				bad(line, "%s: не задан run", name)
			}
		case "action":
			if n.Uses != "gitlab.draft" && n.Uses != "gitlab.comments" {
				bad(line, "%s: неизвестное действие %q", name, n.Uses)
			}
		case "gate", "triage", "source":
		default:
			bad(line, "%s: неизвестный вид узла %q", name, n.Kind)
		}
		for field, path := range map[string]string{"prompt": n.Prompt, "skill": n.Skill, "output": n.Output} {
			if path == "" {
				continue
			}
			b, err := fs.ReadFile(assets, path)
			if err != nil {
				bad(line, "%s: %s указывает на несуществующий файл %s", name, field, path)
			} else if field == "output" {
				if _, err := contract.Compile(b); err != nil {
					bad(line, "%s: output %s — не корректная JSON-схема: %v", name, path, err)
				} else if err := contract.Strict(b); err != nil {
					bad(line, "%s: output %s не годится для строгого вывода Codex: %v", name, path, err)
				}
			}
		}
	}
	if g.Schema != "" {
		if _, err := fs.Stat(assets, g.Schema); err != nil {
			bad(0, "$schema: несуществующий файл %s", g.Schema)
		}
	}

	var roots []string
	for _, cmd := range sortedKeys(g.Entries) {
		if g.Nodes[g.Entries[cmd]] == nil {
			bad(0, "entries.%s: узла %q нет", cmd, g.Entries[cmd])
		} else {
			roots = append(roots, g.Entries[cmd])
		}
	}

	adj := map[string][]string{}
	uncond := map[string]int{}
	for i := range g.Edges {
		e := &g.Edges[i]
		src := g.Nodes[e.From]
		if e.From != "start" && src == nil {
			bad(e.Line, "from: узла %q нет", e.From)
		}
		if e.From == "start" && e.When != "" {
			bad(e.Line, "ребро из start не может иметь when")
		}
		if len(e.To) == 0 || e.Guard.Max < 0 {
			bad(e.Line, "ребро должно иметь цель и неотрицательный лимит")
		}
		if src != nil && e.When != "" && !has(results[src.Kind], e.When) {
			bad(e.Line, "when: %q недопустим после узла %q вида %s", e.When, e.From, src.Kind)
		}
		if e.When == "" && e.From != "start" {
			uncond[e.From]++
		}
		for _, to := range e.To {
			if to == "start" {
				bad(e.Line, "start бывает только источником")
			} else if g.Nodes[to] == nil {
				bad(e.Line, "to: узла %q нет", to)
			} else {
				if e.From != "start" {
					adj[e.From] = append(adj[e.From], to)
				} else {
					roots = append(roots, to)
				}
			}
		}
	}
	for from, n := range uncond {
		if n > 1 {
			bad(g.lines[from], "%s: %d исходных ребра без условия — обход неоднозначен", from, n)
		}
	}

	if seen := reachable(adj, roots); len(seen) < len(g.Nodes) {
		for name := range g.Nodes {
			if !seen[name] {
				bad(g.lines[name], "%s: недостижим из start и точек входа", name)
			}
		}
	}

	rev, loose := map[string][]string{}, map[string]bool{}
	for from, tos := range adj {
		for _, to := range tos {
			rev[to] = append(rev[to], from)
		}
		loose[from] = true
	}
	// Приёмник — узел без исходящих рёбер или триаж: его результат done заканчивает обход.
	var sinks []string
	for name := range g.Nodes {
		if !loose[name] || g.Nodes[name] == nil || g.Nodes[name].Kind == "triage" {
			sinks = append(sinks, name)
		}
	}
	if len(sinks) == 0 {
		bad(0, "нет узла без исходящих рёбер: обход не закончится")
	} else {
		fine := reachable(rev, sinks)
		for name := range g.Nodes {
			if !fine[name] {
				bad(g.lines[name], "%s: отсюда не достичь узла без исходящих рёбер", name)
			}
		}
	}

	// Цикл обязан проходить через триаж или ребро с guard, иначе он бесконечен.
	loops := map[string][]string{}
	for _, e := range g.Edges {
		for _, to := range e.To {
			if g.Nodes[to] != nil && g.Nodes[to].Kind != "triage" && e.Guard.Max == 0 {
				loops[e.From] = append(loops[e.From], to)
			}
		}
	}
	if c := cycle(loops); c != nil {
		line := 0
		for i := range g.Edges {
			if e := &g.Edges[i]; e.From == c[0] && has(e.To, c[1]) {
				line = e.Line
			}
		}
		bad(line, "цикл %s без guard и триажа: обход бесконечен", strings.Join(append(c, c[0]), " → "))
	}
	return ps
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
