// Command hz — фабрика вокруг твоего Codex: hz new, hz review, hz attach.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	hz "hz"
	"hz/internal/git"
	"hz/internal/graph"
	"hz/internal/harness"
	"hz/internal/runner"
	"hz/internal/store"
)

const usage = `hz — фабрика вокруг твоего Codex

  hz init [--base ветка] [--gate команда]    настроить проект и установить навык Codex
  hz doctor [--flow имя]     проверить окружение без запуска моделей
  hz version                 версия hz
  hz                         задачи: что ждёт тебя, что идёт, что сделано
  hz new [--flow имя] <задача>    ветка, worktree, writer открывается в Codex; после выхода — гейт и ревью
  hz review <id>             сдать на ревью или продолжить цикл
  hz attach <id>             открыть сессию writer
  hz stop <id>               остановить цикл в другом терминале
  hz finish <id>             завершить вручную после исчерпания циклов
  hz abort <id>              отменить задачу; ветка и worktree остаются
  hz report <id>             итоги ревью
  hz serve [--port N]        доска из ~/.config/hz/config.yaml или текущего проекта
  hz serve --auto            подключать проекты при hz new и hz review
  hz serve --config PATH     открыть доску по другому списку
  hz serve --local           показать только текущий репозиторий
  hz flows [имя]             список сценариев или YAML одного сценария
  hz submit --flow имя --task текст -- файлы   ревью из открытой сессии Codex
  hz submit --flow review-mr --mr URL [--mr-data файл]   ревью MR, с данными из MCP — через Codex
  hz next [--report файл] <id> [файлы...]     вернуть исправления текущего writer
  hz publish <id>             показать черновик GitLab, --confirm для публикации
  hz publish --record файл <id>   записать результат отправки через GitLab MCP
  hz validate <граф.yaml>    проверить определение графа
`

// project — hz.yaml в корне репозитория.
type project struct {
	Base string `yaml:"base"`
	Gate string `yaml:"gate"`
}

// Не передаём токен публикации дочерним CLI агентов и командам из проекта.
var gitlabToken string

const version = "v0.1.0"

func main() {
	gitlabToken = os.Getenv("HZ_GITLAB_TOKEN")
	os.Unsetenv("HZ_GITLAB_TOKEN")
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "✕ "+err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd, rest := "", args
	if len(args) > 0 {
		cmd, rest = args[0], args[1:]
	}
	switch cmd {
	case "":
		return list()
	case "version", "--version", "-v":
		if len(rest) > 0 {
			return errors.New("hz version")
		}
		fmt.Println("hz", version)
		return nil
	case "init":
		return initCmd(rest)
	case "doctor":
		return doctorCmd(rest)
	case "new":
		return newCmd(rest)
	case "flows":
		return listFlows(rest)
	case "submit":
		return submitCmd(rest)
	case "next":
		return nextCmd(rest)
	case "publish":
		return publishCmd(rest)
	case "serve":
		return serveCmd(rest)
	case "validate":
		return validateCmd(rest)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "review", "attach", "stop", "finish", "abort", "report":
		if len(rest) != 1 || rest[0] == "" {
			return fmt.Errorf("hz %s <id>", cmd)
		}
		commands := map[string]func(*env, *store.Run) error{
			"review": reviewCmd, "attach": attachCmd, "stop": stopCmd, "finish": finishCmd, "abort": abortCmd, "report": reportCmd,
		}
		e, err := openEnv()
		if err != nil {
			return err
		}
		run, err := e.load(rest[0])
		if err != nil {
			return err
		}
		if err := e.restore(run); err != nil {
			return err
		}
		if cmd == "review" {
			registerProject(e.root)
		}
		return commands[cmd](e, run)
	}
	fmt.Print(usage)
	return fmt.Errorf("неизвестная команда %q", cmd)
}

// env — репозиторий, его настройки, граф задачи и терминал.
type env struct {
	root string
	p    project
	g    *graph.Graph
	t    *term
}

func openEnv() (*env, error) {
	root, err := git.Root(".")
	if err != nil {
		return nil, err
	}
	var p project
	b, err := os.ReadFile(filepath.Join(root, "hz.yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("в %s нет hz.yaml — выполни hz init", root)
	}
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	if p.Base == "" {
		p.Base = "main"
	}
	return &env{root: root, p: p, t: newTerm()}, nil
}

// stateHome — каталог состояния hz: worktree задач и конфиг агента OpenCode.
func stateHome() string {
	if s := os.Getenv("HZ_STATE"); s != "" {
		return s
	}
	if s := os.Getenv("XDG_STATE_HOME"); s != "" {
		return filepath.Join(s, "hz")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "hz")
}

func (e *env) deps() (runner.Deps, error) {
	agents := map[string]harness.Runner{}
	for _, n := range e.g.Nodes {
		if n.Kind != "harness" || agents[n.Harness] != nil {
			continue
		}
		var err error
		switch n.Harness {
		case "codex":
			agents[n.Harness], err = harness.NewCodex()
		case "opencode":
			agents[n.Harness], err = harness.NewOpenCode(stateHome())
		}
		if err != nil {
			return runner.Deps{}, err
		}
	}
	return runner.Deps{Harness: agents, Assets: hz.FS,
		Gate: e.p.Gate, Ask: e.t.ask, Live: e.t.live, Step: e.t.step, Out: e.t.print}, nil
}

func (e *env) runner(run *store.Run) (*runner.Runner, error) {
	d, err := e.deps()
	if err != nil {
		return nil, err
	}
	return runner.New(run, e.g, d)
}

// load находит задачу по id или уникальному началу id.
func (e *env) load(id string) (*store.Run, error) {
	all := store.List(e.root)
	var hits []*store.Run
	for _, r := range all {
		if r.State.ID == id {
			return r, nil
		}
		if strings.HasPrefix(r.State.ID, id) {
			hits = append(hits, r)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return nil, fmt.Errorf("задача %s не найдена в %s", id, e.root)
	}
	return nil, fmt.Errorf("%s подходит к нескольким задачам: %s", id, ids(hits))
}

func ids(runs []*store.Run) string {
	var out []string
	for _, r := range runs {
		out = append(out, r.State.ID)
	}
	return strings.Join(out, ", ")
}

func newID(task string) string {
	slug := []string{}
	for _, w := range strings.Fields(strings.ToLower(strings.TrimPrefix(firstLine(task), "#"))) {
		if len(slug) == 2 {
			continue
		}
		if s := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
				return r
			}
			return -1
		}, w); s != "" && s != "-" {
			slug = append(slug, strings.Trim(s, "-"))
		}
	}
	if len(slug) == 0 {
		slug = []string{"task"}
	}
	s := strings.Join(slug, "-")
	if len(s) > 24 {
		s = s[:24]
	}
	return time.Now().Format("20060102-1504") + "-" + s
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

func isTerminal() bool {
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// cyclePID возвращает pid цикла, если он идёт в другом терминале.
func cyclePID(run *store.Run) (int, bool) {
	b, err := os.ReadFile(run.Path("cycle.pid"))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	out, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err == nil { // linux
		return pid, strings.Contains(string(out), "hz")
	}
	if p, _ := os.FindProcess(pid); p != nil && p.Signal(syscall.Signal(0)) == nil {
		out, _ := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
		return pid, strings.Contains(string(out), "hz") // переиспользованный pid чужого процесса не считается
	}
	return 0, false
}
