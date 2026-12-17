package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"hz/internal/git"
	"hz/internal/store"
)

func TestBoardConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	if paths, err := boardConfig(""); err != nil || paths != nil {
		t.Fatalf("без конфигурации нужен локальный режим: %v %v", paths, err)
	}
	path := filepath.Join(home, "hz", "config.yaml")
	if _, err := boardConfig(path); err == nil {
		t.Fatal("пропущен отсутствующий файл --config")
	}
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("repositories:\n  api: ~/dev/api\n  web: /dev/web\n")
	paths, err := boardConfig("")
	if err != nil || paths["api"] != filepath.Join(home, "dev", "api") || paths["web"] != "/dev/web" {
		t.Fatalf("%v %v", paths, err)
	}
	for _, body := range []string{"{}", "repositories: {}", "repositories: {a: data}", "repositories: {../a: /dev}", "repositories: {a: /a, a: /b}"} {
		write(body)
		if _, err := boardConfig(path); err == nil {
			t.Errorf("принята неверная конфигурация %q", body)
		}
	}
}

func TestOpenRepos(t *testing.T) {
	dir := t.TempDir()
	for _, project := range []string{"one/api", "two/api"} {
		if out, err := exec.Command("git", "init", "-q", filepath.Join(dir, project)).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	left, right := filepath.Join(dir, "one/api"), filepath.Join(dir, "two/api")
	t.Chdir(dir)
	repos, err := openRepos(map[string]string{"b": right, "a": left, "missing": filepath.Join(dir, "missing")})
	if err != nil {
		t.Fatal(err)
	}
	defer closeRepos(repos)
	if len(repos) != 3 || repos[0].Name != "a" || repos[0].Root == nil || repos[1].Root == nil || repos[2].Root != nil {
		t.Fatal(repos)
	}
	const id = "20261214-1231-sup-123"
	if worktreePath(left, id) == worktreePath(right, id) {
		t.Fatal("одинаковые пути worktree для разных проектов")
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(left, alias); err != nil {
		t.Fatal(err)
	}
	if dup, err := openRepos(map[string]string{"a": left, "alias": alias}); err == nil {
		closeRepos(dup)
		t.Fatal("дважды подключён один каталог")
	}
	if err := os.Mkdir(filepath.Join(left, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if other, err := openRepos(map[string]string{"wrong": filepath.Join(left, "sub")}); err == nil {
		closeRepos(other)
		t.Fatal("подключён родительский проект")
	}
	t.Chdir(left)
	local, err := openRepos(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeRepos(local)
	if len(local) != 1 || local[0].Name != "" || local[0].Root == nil {
		t.Fatal(local)
	}
}

func TestAutomaticProjects(t *testing.T) {
	t.Setenv("HZ_STATE", t.TempDir())
	d := &discovery{}
	defer d.close()
	if len(d.snapshot()) != 0 {
		t.Fatal("в новом каталоге состояния уже есть проекты")
	}
	var wg sync.WaitGroup
	const id = "20261214-1231-sup-123"
	for i := 0; i < 2; i++ {
		dir := filepath.Join(t.TempDir(), "api")
		if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if err := os.WriteFile(filepath.Join(dir, "hz.yaml"), []byte("base: main\n"), 0600); err != nil {
			t.Fatal(err)
		}
		root, err := git.Root(dir)
		if err != nil {
			t.Fatal(err)
		}
		task, err := store.Create(root, id, "SUP-123", "main", "abc", "hz/"+id, "/tmp/test", store.Packet{})
		if err != nil {
			t.Fatal(err)
		}
		task.State.Status = "done"
		if err := task.Save(); err != nil {
			t.Fatal(err)
		}
		t.Chdir(root)
		// Завершённая задача открывает отчёт без вызова агентов.
		if err := run([]string{"review", id}); err != nil {
			t.Fatal(err)
		}
		d.checked = time.Time{}
		if projects := d.snapshot(); len(projects) != i+1 {
			t.Fatalf("после hz review открыто %d проектов", len(projects))
		}
		for range 3 {
			wg.Go(func() {
				if err := rememberProject(root); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}
	if err := rememberProject(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	again := &discovery{}
	defer again.close()
	projects := again.snapshot()
	if len(projects) != 2 || projects[0].Name == projects[1].Name || projects[0].Label != "api" || projects[1].Label != "api" {
		t.Fatalf("после перезапуска %v", projects)
	}
}
