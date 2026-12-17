package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitDoctor(t *testing.T) {
	home, root, write, gitCmd := submitFixture(t)
	if err := os.Remove("hz.yaml"); err != nil {
		t.Fatal(err)
	}
	gitCmd("branch", "-m", "master")
	if err := run([]string{"init", "--gate", "echo 'ok: test'"}); err != nil {
		t.Fatal(err)
	}
	e, err := openEnv()
	if err != nil || e.p.Base != "master" || e.p.Gate != "echo 'ok: test'" {
		t.Fatal(e, err)
	}
	if out := gitCmd("check-ignore", "runs/a"); out != "runs/a\n" {
		t.Fatal(out)
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	excl := filepath.Join(root, ".git/info/exclude")
	initial := read(excl)
	skill := filepath.Join(home, "codex/skills/hz/SKILL.md")
	want := read(skill)
	if !strings.Contains(want, "name: hz") {
		t.Fatal("навык не установлен")
	}
	write(skill, "личные инструкции")
	if err := run([]string{"init", "--base", "other"}); err != nil {
		t.Fatal(err)
	}
	if read(skill) != "личные инструкции" || read(excl) != initial || !strings.Contains(read("hz.yaml"), "master") {
		t.Fatal("повторный init изменил настройки")
	}
	t.Chdir(home)
	if err := run([]string{"init", "--skill-only", "--update-skill"}); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(skill + ".backup-*")
	if len(matches) != 1 || read(matches[0]) != "личные инструкции" || read(skill) != want {
		t.Fatal("обновление навыка")
	}
	t.Chdir(root)
	for _, k := range []string{"HZ_CODEX", "HZ_OPENCODE"} {
		write(os.Getenv(k), "#!/bin/sh\ntouch should-not-run\n")
	}
	if err := run([]string{"doctor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("should-not-run"); !os.IsNotExist(err) {
		t.Fatal("doctor вызвал CLI модели")
	}
	t.Setenv("HZ_OPENCODE", filepath.Join(home, "missing"))
	if err := run([]string{"doctor"}); err != nil {
		t.Fatal("OpenCode не обязателен", err)
	}
	cfg := filepath.Join(home, "hz")
	if err := os.MkdirAll(cfg, 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(cfg, "workers.yaml"), "rules: {harness: opencode}")
	if run([]string{"doctor"}) == nil {
		t.Fatal("нет OpenCode")
	}
	if run([]string{"doctor", "--flow", "unknown"}) == nil {
		t.Fatal("неизвестный сценарий")
	}
}

func TestInitLinkedWorktree(t *testing.T) {
	_, root, _, gitCmd := submitFixture(t)
	gitCmd("branch", "release")
	gitCmd("remote", "add", "origin", root)
	gitCmd("update-ref", "refs/remotes/origin/release", "HEAD")
	gitCmd("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/release")
	wt := filepath.Join(t.TempDir(), "tree")
	gitCmd("worktree", "add", "--detach", wt)
	t.Chdir(wt)
	if err := run([]string{"init", "--no-skill"}); err != nil {
		t.Fatal(err)
	}
	e, err := openEnv()
	if err != nil || e.p.Base != "release" {
		t.Fatal(e, err)
	}
	gitCmd("check-ignore", "runs/test")
	t.Chdir(root)
	gitCmd("check-ignore", "runs/test")
}

func TestInitTrackedRuns(t *testing.T) {
	_, _, write, gitCmd := submitFixture(t)
	if err := os.Mkdir("runs", 0700); err != nil {
		t.Fatal(err)
	}
	write("runs/file", "existing")
	gitCmd("add", "-f", "runs/file")
	if err := run([]string{"init"}); err == nil || !strings.Contains(err.Error(), "already tracks") {
		t.Fatal(err)
	}
}
