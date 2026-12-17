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

const usage = `hz — independent code reviews from your Codex session

  hz init [--base branch] [--gate command]  Set up this project and install the Codex skill
  hz doctor [--flow name]                   Check local setup without calling models
  hz version                                Print the installed version
  hz                                        List tasks by status
  hz new [--flow name] <task>               Create a branch and worktree, then open Codex
  hz review <id>                            Submit or resume a review
  hz attach <id>                            Open the writer session
  hz stop <id>                              Stop a review running in another terminal
  hz finish <id>                            Finish manually after the cycle limit
  hz abort <id>                             Cancel a task and keep its branch and worktree
  hz report <id>                            Show the review report
  hz serve [--port N]                       Open the configured or current project board
  hz serve --auto                           Discover projects as tasks are submitted
  hz serve --config PATH                    Use a custom repository list
  hz serve --local                          Show only this repository
  hz flows [name]                           List flows or print a flow as YAML
  hz submit --flow name --task text -- files
                                            Review changes from your Codex session
  hz submit --flow review-mr --mr URL [--mr-data file]
                                            Review an MR with optional GitLab MCP data
  hz next [--report file] <id> [files...]   Submit fixes from the current writer
  hz publish <id>                           Preview a GitLab draft, add --confirm to publish
  hz publish --record file <id>             Record comments posted via GitLab MCP
  hz validate <graph.yaml>                  Validate a graph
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
	return fmt.Errorf("unknown command %q", cmd)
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
		return nil, fmt.Errorf("no hz.yaml in %s. Run hz init", root)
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
		return nil, fmt.Errorf("task %s not found in %s", id, e.root)
	}
	return nil, fmt.Errorf("%s matches multiple tasks: %s", id, ids(hits))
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
