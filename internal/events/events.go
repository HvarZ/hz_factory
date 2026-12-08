// Package events — общий журнал шага: родной поток харнеса переводится в одно событие на строку.
package events

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Event — общая оболочка; поля добавляются по kind.
type Event struct {
	Seq       int       `json:"seq"`
	Ts        time.Time `json:"ts"`
	Node      string    `json:"node"`
	Round     int       `json:"round"`
	Kind      string    `json:"kind"` // start | message | tool | edit | usage | note | done | error
	Harness   string    `json:"harness,omitempty"`
	Model     string    `json:"model,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
	Argv      []string  `json:"argv,omitempty"`
	Text      string    `json:"text,omitempty"`
	ID        string    `json:"id,omitempty"`
	Tool      string    `json:"tool,omitempty"` // shell | read | search | mcp | web | other
	Title     string    `json:"title,omitempty"`
	Status    string    `json:"status,omitempty"` // running | ok | error
	Ms        int64     `json:"ms,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	File      string    `json:"file,omitempty"`
	Add       int       `json:"add,omitempty"`
	Del       int       `json:"del,omitempty"`
	Input     int       `json:"input,omitempty"`
	Output    int       `json:"output,omitempty"`
	Cached    int       `json:"cached,omitempty"`
	OK        bool      `json:"ok,omitempty"`
	Message   string    `json:"message,omitempty"`
}

type Usage struct{ Input, Output, Cached int }

// Journal пишет events.jsonl и raw.jsonl шага и зовёт live для живой ленты.
type Journal struct {
	mu    sync.Mutex
	file  *os.File
	raw   *os.File
	seq   int
	node  string
	round int
	live  func(Event)
	usage Usage
}

func New(dir, node string, round int, live func(Event)) (*Journal, error) {
	f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	raw, err := os.OpenFile(filepath.Join(dir, "raw.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		f.Close()
		return nil, err
	}
	return &Journal{file: f, raw: raw, node: node, round: round, live: live}, nil
}

// Add дополняет событие служебными полями и пишет его в журнал.
func (j *Journal) Add(e Event) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	e.Seq, e.Ts, e.Node, e.Round = j.seq, time.Now(), j.node, j.round
	if e.Kind == "usage" {
		j.usage.Input += e.Input
		j.usage.Output += e.Output
		j.usage.Cached += e.Cached
	}
	if b, err := json.Marshal(e); err == nil {
		j.file.Write(append(b, '\n'))
	}
	if j.live != nil {
		j.live(e)
	}
}

// Raw пишет строку родного потока как есть.
func (j *Journal) Raw(line []byte) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.raw.Write(append(line, '\n'))
}

func (j *Journal) Usage() Usage {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.usage
}

func (j *Journal) Close() {
	j.file.Close()
	j.raw.Close()
}

// Clip обрезает текст до n символов и сворачивает переносы.
func Clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}
