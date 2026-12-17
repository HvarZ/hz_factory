// Package asks хранит вопросы задачи в runs/<id>/asks.json.
package asks

import (
	"errors"
	"io/fs"
	"slices"
	"time"

	"hz/internal/store"
)

// Ask — обращение к человеку.
type Ask struct {
	ID       int       `json:"id"`
	From     string    `json:"from"` // writer | triage | system
	Kind     string    `json:"kind"` // handoff | writer | dispute | exhausted | failed | guard
	Ref      string    `json:"ref,omitempty"`
	Text     string    `json:"text"`
	Options  []string  `json:"options"`
	Actions  []string  `json:"actions,omitempty"`
	State    string    `json:"state"` // open | answered
	Answer   string    `json:"answer,omitempty"`
	Created  time.Time `json:"created"`
	Answered time.Time `json:"answered,omitzero"`
	Worktree string    `json:"worktree,omitempty"` // терминал предложит открыть каталог
	Log      string    `json:"log,omitempty"`      // терминал покажет хвост этого файла
}

type Queue struct {
	path string
	Asks []Ask `json:"asks"`
}

func Load(path string) (*Queue, error) {
	q := &Queue{path: path}
	if err := store.ReadJSON(path, q); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return q, nil
}

func (q *Queue) Save() error { return store.WriteJSON(q.path, q) }

// В старых задачах сохранялись только подписи. Порядок вариантов был фиксирован.
func (a Ask) Action(answer string) string {
	i := slices.Index(a.Options, answer)
	if i < 0 || a.Kind == "writer" {
		return ""
	}
	actions := a.Actions
	if len(actions) == 0 {
		switch a.Kind {
		case "handoff":
			actions = []string{"review", "edit", "postpone"}
			if a.Log != "" {
				actions = []string{"edit", "override", "postpone"}
			}
		case "dispute":
			actions = []string{"accept_writer", "accept_reviewer", "repeat", "cancel"}
		case "exhausted":
			actions = []string{"extend", "take", "cancel"}
		case "failed", "guard":
			actions = []string{"retry", "cancel"}
		}
	}
	if i >= len(actions) {
		return ""
	}
	return actions[i]
}

// Add задаёт вопрос и возвращает его с номером.
func (q *Queue) Add(a Ask) Ask {
	id := 0
	for _, x := range q.Asks {
		if x.ID > id {
			id = x.ID
		}
	}
	a.ID, a.State, a.Created = id+1, "open", time.Now()
	q.Asks = append(q.Asks, a)
	return a
}

func (q *Queue) Open() []Ask {
	var out []Ask
	for _, a := range q.Asks {
		if a.State == "open" {
			out = append(out, a)
		}
	}
	return out
}

// HasKind проверяет, что есть открытый вопрос такого вида.
func (q *Queue) HasKind(kind string) bool {
	for _, a := range q.Open() {
		if a.Kind == kind {
			return true
		}
	}
	return false
}

// HasOpen проверяет, что по узлу уже есть открытый вопрос.
func (q *Queue) HasOpen(kind, ref string) bool {
	for _, a := range q.Open() {
		if a.Kind == kind && a.Ref == ref {
			return true
		}
	}
	return false
}

func (q *Queue) Answer(id int, answer string) {
	for i := range q.Asks {
		if q.Asks[i].ID == id && q.Asks[i].State == "open" {
			q.Asks[i].State, q.Asks[i].Answer, q.Asks[i].Answered = "answered", answer, time.Now()
		}
	}
}
