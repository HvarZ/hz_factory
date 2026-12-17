// Package store хранит состояние задачи в runs/<id>/.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Packet — то, что writer получает на входе.
type Packet struct {
	Task     string   `json:"task"`               // текст задачи
	Criteria []string `json:"criteria,omitempty"` // что считать готовым
	Proofs   []string `json:"proofs,omitempty"`   // cmd: … или test: … — гейт запускает как команды
	Scope    []string `json:"scope,omitempty"`    // какие файлы менять
}

// Step — одно выполнение узла графа.
type Step struct {
	Dir       string    `json:"dir"` // nodes/<узел>/r<круг>-<номер>
	Node      string    `json:"node"`
	Round     int       `json:"round"`
	Attempt   int       `json:"attempt"`
	ReviewSHA string    `json:"review_sha,omitempty"`
	Mode      string    `json:"mode"` // interactive | headless
	Started   time.Time `json:"started"`
	Ended     time.Time `json:"ended,omitzero"`
	Status    string    `json:"status"` // running | ok | error | pass | fail | continue | done
	Result    string    `json:"result,omitempty"`
	Summary   string    `json:"summary,omitempty"`
	Note      string    `json:"note,omitempty"`
}

// Finished сообщает, что шаг дошёл до конца — с любым результатом.
func (s Step) Finished() bool { return !s.Ended.IsZero() }

// Done сообщает, что шаг завершён успешно: по нему идут рёбра без условия.
func (s Step) Done() bool {
	return s.Finished() && (s.Result == "ok" || s.Result == "pass" || s.Result == "continue" || s.Result == "done")
}

type MR struct {
	URL   string `json:"url"`
	IID   int    `json:"iid"`
	Base  string `json:"base_sha"`
	Start string `json:"start_sha"`
	Head  string `json:"head_sha"`
}
type Comment struct {
	ID   string `json:"id"`
	File string `json:"file"`
	Line int    `json:"line"`
	Body string `json:"body"`
	Sent bool   `json:"sent,omitempty"`
}
type Publication struct {
	Kind     string    `json:"kind"`
	SHA      string    `json:"sha"`
	Title    string    `json:"title"`
	Body     string    `json:"body"`
	Comments []Comment `json:"comments,omitempty"`
	URL      string    `json:"url,omitempty"`
}

// State — состояние задачи; единственный источник для интерфейса и итогов.
type State struct {
	Flow            string         `json:"flow,omitempty"`
	FlowYAML        string         `json:"flow_yaml,omitempty"`
	External        bool           `json:"external,omitempty"`
	PendingWriter   string         `json:"pending_writer,omitempty"`
	MR              *MR            `json:"mr,omitempty"`
	Writer          string         `json:"writer,omitempty"`
	SessionComments bool           `json:"session_comments,omitempty"`
	CodexComments   bool           `json:"codex_comments,omitempty"`
	Publication     *Publication   `json:"publication,omitempty"`
	ID              string         `json:"id"`
	Title           string         `json:"title"`
	Status          string         `json:"status"` // writing | review | waiting | done | taken | cancelled
	Reason          string         `json:"reason,omitempty"`
	Repo            string         `json:"repo"`
	Base            string         `json:"base"`
	BaseSHA         string         `json:"base_sha,omitempty"`
	Branch          string         `json:"branch"`
	Worktree        string         `json:"worktree"`
	SessionID       string         `json:"session_id,omitempty"`
	Round           int            `json:"round"`
	MaxRounds       int            `json:"max_rounds"`
	Packet          Packet         `json:"packet"`
	Steps           []Step         `json:"steps"`
	Guards          map[string]int `json:"guards,omitempty"`
	Answer          string         `json:"answer,omitempty"` // ответ человека, который ждёт следующий ход writer
	Assumptions     []string       `json:"assumptions,omitempty"`
	Outcome         string         `json:"outcome,omitempty"` // converged | collected | escalated | exhausted | manual
	Created         time.Time      `json:"created"`
	Updated         time.Time      `json:"updated"`
}

// DiffBase возвращает точку ответвления. В старых задачах сохранено только имя ветки.
func (s *State) DiffBase() string {
	if s.BaseSHA != "" {
		return s.BaseSHA
	}
	return s.Base
}

// Run — каталог задачи runs/<id>/.
type Run struct {
	Root  string // корень репозитория
	Dir   string // runs/<id>
	State State
	mu    sync.Mutex
}

var idRe = regexp.MustCompile(`^\d{8}-\d{4}-[a-z0-9-]+$`)

// ValidID проверяет имя каталога задачи.
func ValidID(id string) bool { return idRe.MatchString(id) }

func Create(root, id, title, base, baseSHA, branch, worktree string, p Packet) (*Run, error) {
	r := &Run{Root: root, Dir: filepath.Join(root, "runs", id), State: State{
		ID: id, Title: title, Status: "writing", Repo: filepath.Base(root), Base: base, BaseSHA: baseSHA, Branch: branch, Worktree: worktree,
		Round: 1, MaxRounds: 6, Packet: p, Guards: map[string]int{}, Created: time.Now(),
	}}
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return nil, err
	}
	return r, r.Save()
}

func Load(root, id string) (*Run, error) {
	if id == "" || strings.ContainsAny(id, "/\\") || id == "." || id == ".." {
		return nil, fmt.Errorf("invalid task ID: %q", id)
	}
	r := &Run{Root: root, Dir: filepath.Join(root, "runs", id)}
	if err := ReadJSON(filepath.Join(r.Dir, "state.json"), &r.State); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("task not found: %s", id)
		}
		return nil, err
	}
	if r.State.Guards == nil {
		r.State.Guards = map[string]int{}
	}
	return r, nil
}

// List возвращает задачи репозитория, новые сверху.
func List(root string) []*Run {
	entries, _ := os.ReadDir(filepath.Join(root, "runs"))
	var out []*Run
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if r, err := Load(root, e.Name()); err == nil {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].State.Created.After(out[j].State.Created) })
	return out
}

func (r *Run) Save() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.State.Updated = time.Now()
	return WriteJSON(filepath.Join(r.Dir, "state.json"), r.State)
}

// Path собирает путь внутри каталога задачи.
func (r *Run) Path(parts ...string) string {
	return filepath.Join(append([]string{r.Dir}, parts...)...)
}

// Last возвращает последний запуск узла.
func (r *Run) Last(node string) (Step, bool) {
	var s Step
	var ok bool
	for _, x := range r.State.Steps {
		if x.Node == node && (!ok || !x.Started.Before(s.Started)) {
			s, ok = x, true
		}
	}
	return s, ok
}

// LastDone возвращает последний успешный запуск узла.
func (r *Run) LastDone(node string) (Step, bool) {
	for i := len(r.State.Steps) - 1; i >= 0; i-- {
		if s := r.State.Steps[i]; s.Node == node && s.Done() {
			return s, true
		}
	}
	return Step{}, false
}

// Count считает запуски узла в круге.
func (r *Run) Count(node string, round int) int {
	n := 0
	for _, s := range r.State.Steps {
		if s.Node == node && s.Round == round {
			n++
		}
	}
	return n
}

// WriteJSON пишет JSON атомарно: временный файл и переименование.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w: %s", err, path)
	}
	return json.Unmarshal(b, v)
}

func (s State) ChatComments() bool { return s.SessionComments || s.CodexComments }
func (s State) WriterID() string {
	if s.Writer == "" {
		return "codex"
	}
	return s.Writer
}
