package harness

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	hz "hz"
)

// Connector describes a native chat handoff and the CLI used for independent workers.
type Connector struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Command    string   `json:"command"`
	Writer     bool     `json:"writer"`
	Worker     bool     `json:"worker"`
	Terminal   bool     `json:"terminal"`
	Efforts    []string `json:"efforts"`
	SessionEnv string   `json:"-"`
	build      func(string) Runner
}

var efforts = []string{"minimal", "low", "medium", "high", "xhigh"}

var Connectors = []Connector{
	{ID: "codex", Name: "Codex", Command: "$hz", Writer: true, Worker: true, Terminal: true, Efforts: efforts, SessionEnv: "CODEX_THREAD_ID",
		build: func(bin string) Runner { return &Codex{Bin: bin, Home: configHome("CODEX_HOME", ".codex")} }},
	{ID: "opencode", Name: "OpenCode", Command: "/hz", Writer: true, Worker: true, Efforts: efforts, SessionEnv: "OPENCODE_SESSION_ID",
		build: func(bin string) Runner { return &OpenCode{Bin: bin} }},
	{ID: "claude", Name: "Claude Code", Command: "/hz", Writer: true, Worker: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}, SessionEnv: "CLAUDE_SESSION_ID",
		build: func(bin string) Runner { return &Claude{Bin: bin} }},
}

func Lookup(id string) (Connector, error) {
	for _, c := range Connectors {
		if c.ID == id {
			return c, nil
		}
	}
	return Connector{}, fmt.Errorf("unknown connector %q (choose codex, opencode or claude)", id)
}

func (c Connector) Binary() (string, error) {
	key := "HZ_" + strings.ToUpper(c.ID)
	bin := os.Getenv(key)
	if bin == "" {
		bin = c.ID
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return "", fmt.Errorf("check PATH or %s", key)
	}
	return filepath.Abs(path)
}

func (c Connector) New() (Runner, error) {
	bin, err := c.Binary()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Name, err)
	}
	return c.build(bin), nil
}

func configHome(key, folder string) string {
	if path := os.Getenv(key); path != "" {
		return path
	}
	user, _ := os.UserHomeDir()
	return filepath.Join(user, folder)
}

func (c Connector) SkillPath() string {
	switch c.ID {
	case "claude":
		return filepath.Join(configHome("CLAUDE_CONFIG_DIR", ".claude"), "skills", "hz", "SKILL.md")
	case "opencode":
		return filepath.Join(configHome("XDG_CONFIG_HOME", ".config"), "opencode", "commands", "hz.md")
	default:
		return filepath.Join(configHome("CODEX_HOME", ".codex"), "skills", "hz", "SKILL.md")
	}
}

func (c Connector) Instructions() ([]byte, error) {
	raw, err := hz.FS.ReadFile("skills/hz/SKILL.md")
	if err != nil {
		return nil, err
	}
	body := strings.NewReplacer("$hz", c.Command, "--writer codex", "--writer "+c.ID).Replace(string(raw))
	if c.ID == "opencode" {
		body = strings.Replace(body, "name: hz\n", "", 1)
	}
	if c.ID == "claude" {
		body = strings.Replace(body, "name: hz\n", "name: hz\ndisable-model-invocation: true\n", 1)
		body += "\nPrefix every hz submit and hz publish command with CLAUDE_SESSION_ID='${CLAUDE_SESSION_ID}' to bind GitLab comments to this chat. Stop if the ID is unavailable.\n"
	}
	if c.Command == "/hz" {
		body += "\nUser request: $ARGUMENTS\n"
	}
	return []byte(body), nil
}
