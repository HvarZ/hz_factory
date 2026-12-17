// Package harness адаптирует харнесы: собирает команду, переводит родной поток в общий журнал, достаёт финальное сообщение.
package harness

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"hz/internal/events"
)

// Spec — один запуск харнеса.
type Spec struct {
	Reasoning string
	Dir       string // каталог шага: prompt.md, events.jsonl, raw.jsonl, stderr.log, meta.json
	Node      string
	Round     int
	Worktree  string
	Prompt    string
	Model     string
	ReadOnly  bool   // только чтение
	Isolated  bool   // пустой контекст: без MCP, скиллов и плагинов
	Session   string // ожидаемая сессия; пусто — новая
	Schema    string // файл JSON-схемы финального сообщения
	Timeout   time.Duration
	Live      func(events.Event)
}

type Result struct {
	OK      bool
	Text    string // финальное сообщение
	Session string
}

type Runner interface {
	Run(ctx context.Context, sp Spec) (Result, error)
}

type Terminal interface {
	// Interactive запускает харнес в терминале человека.
	Interactive(sp Spec) (string, error)
	// FindSession находит сессию, открытую в этом каталоге.
	FindSession(worktree string) (string, error)
}

// stream разбирает родной поток построчно и помнит, что случилось: сессию, финальное сообщение, завершение.
type stream interface {
	parse(b []byte, j *events.Journal)
	Session() string
}

type meta struct {
	Argv      []string     `json:"argv"`
	Dir       string       `json:"dir"`
	Started   time.Time    `json:"started"`
	MS        int64        `json:"ms"`
	ExitCode  int          `json:"exit_code"`
	SessionID string       `json:"session_id,omitempty"`
	Model     string       `json:"model,omitempty"`
	Usage     events.Usage `json:"usage"`
}

// execute запускает процесс: сырой stdout уходит в raw.jsonl и в разбор, stderr — в stderr.log.
func execute(ctx context.Context, sp Spec, name string, argv, env []string, dir string, stdin string, st stream) (*events.Journal, int, error) {
	j, err := events.New(sp.Dir, sp.Node, sp.Round, sp.Live)
	if err != nil {
		return nil, 0, err
	}
	defer j.Close()
	started := time.Now()
	j.Add(events.Event{Kind: "start", Harness: name, Model: sp.Model, SessionID: sp.Session, Argv: argv})

	if sp.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, sp.Timeout)
		defer cancel()
	}
	errf, err := os.Create(filepath.Join(sp.Dir, "stderr.log"))
	if err != nil {
		return j, 0, err
	}
	defer errf.Close()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stderr = dir, env, errf
	cmd.Stdin = strings.NewReader(stdin) // промпт через stdin и закрытый EOF: иначе Codex дочитывает stdin в промпт
	cmd.WaitDelay = 5 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return j, 0, err
	}
	if err := cmd.Start(); err != nil {
		return j, 0, fmt.Errorf("could not start %s: %w", argv[0], err)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		j.Raw(line)
		st.parse(line, j)
	}
	scanErr := sc.Err()
	waitErr := cmd.Wait()

	code := 0
	if waitErr != nil {
		code = -1
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			code = ee.ExitCode()
		}
	}
	m := meta{Argv: argv, Dir: dir, Started: started, MS: time.Since(started).Milliseconds(), ExitCode: code,
		SessionID: st.Session(), Model: sp.Model, Usage: j.Usage()}
	if b, err := json.MarshalIndent(m, "", "  "); err == nil {
		os.WriteFile(filepath.Join(sp.Dir, "meta.json"), append(b, '\n'), 0o644)
	}
	j.Add(events.Event{Kind: "done", OK: code == 0 && scanErr == nil, Ms: m.MS})
	return j, code, scanErr
}

// Tail возвращает конец файла — хвост stderr для сообщения об ошибке.
func Tail(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	b = bytes.TrimSpace(b)
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return strings.TrimSpace(string(b))
}
