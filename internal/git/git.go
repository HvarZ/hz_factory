// Package git оборачивает команды git: git ведёт движок, агент — нет.
package git

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func run(dir string, args ...string) (string, error) {
	var buf bytes.Buffer
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(buf.String()))
	}
	return buf.String(), nil
}

func output(dir string, args ...string) ([]byte, error) {
	var out, errb bytes.Buffer
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// Root возвращает корень репозитория для dir.
func Root(dir string) (string, error) {
	out, err := run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", errors.New("hz работает внутри git-репозитория, а этот каталог — не репозиторий")
	}
	return strings.TrimSpace(out), nil
}

func HasRemote(root string) bool {
	_, err := run(root, "remote", "get-url", "origin")
	return err == nil
}

// StartPoint говорит, от чего ответвляться: origin/<base>, если remote есть, иначе локальная ветка.
func StartPoint(root, base string) string {
	if HasRemote(root) {
		return "origin/" + base
	}
	return base
}

func Fetch(root, base string) error {
	_, err := run(root, "fetch", "-q", "origin", base)
	return err
}

// WorktreeAdd создаёт ветку и worktree.
func WorktreeAdd(root, path, branch, start string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return changeWorktrees(root, "add", "-q", path, "-b", branch, start)
}

// Git читает список всех worktree при удалении. Одновременное удаление соседней
// копии может оставить его без commondir. Синхронизируем только операции Git
// в одном репозитории, в том числе между разными процессами hz.
func changeWorktrees(root string, args ...string) error {
	dir, err := output(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(strings.TrimSuffix(string(dir), "\n"), "hz-worktrees.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("не удалось заблокировать список worktree: %w", err)
	}
	_, err = run(root, append([]string{"worktree"}, args...)...)
	return err
}

func HEAD(wt string) (string, error) {
	out, err := run(wt, "rev-parse", "HEAD")
	return strings.TrimSpace(out), err
}

// Status возвращает вывод git status --porcelain: пустой, если изменений нет.
func Status(wt string) (string, error) {
	out, err := run(wt, "status", "--porcelain")
	return out, err
}

// CommitAll коммитит всё, что изменилось в worktree.
func CommitAll(wt, msg string) (hash string, changed bool, err error) {
	st, err := Status(wt)
	if err != nil {
		return "", false, err
	}
	if st == "" {
		return "", false, nil
	}
	if _, err := run(wt, "add", "-A"); err != nil {
		return "", false, err
	}
	if _, err := run(wt, "commit", "-q", "-m", msg); err != nil {
		return "", false, err
	}
	hash, err = HEAD(wt)
	return hash, true, err
}

// Diff — изменения ветки относительно базовой с точки ответвления.
func Diff(wt, base string) ([]byte, error) {
	return output(wt, "diff", "--no-color", base+"...HEAD")
}

// Delta — изменения с коммита from.
func Delta(wt, from string) ([]byte, error) {
	return output(wt, "diff", "--no-color", from+"..HEAD")
}

// ShortStat — строка вида «3 files changed, 58 insertions(+), 13 deletions(-)».
func ShortStat(wt, base string) (string, error) {
	out, err := output(wt, "diff", "--shortstat", base+"...HEAD")
	return strings.TrimSpace(string(out)), err
}

func ChangedFiles(wt, base string) ([]string, error) {
	out, err := output(wt, "diff", "--name-only", base+"...HEAD")
	if err != nil {
		return nil, err
	}
	return strings.Fields(strings.TrimSpace(string(out))), nil
}

// ReviewCopy создаёт отдельную копию проверяемого коммита без ветки.
// Удалять с --force можно только эту временную копию.
func ReviewCopy(root, sha string) (string, func() error, error) {
	dir, err := os.MkdirTemp("", "hz-review-*")
	if err != nil {
		return "", nil, err
	}
	wt := filepath.Join(dir, "repo")
	if err := changeWorktrees(root, "add", "--detach", "-q", wt, sha); err != nil {
		return "", nil, errors.Join(err, os.RemoveAll(dir))
	}
	return wt, func() error {
		if err := changeWorktrees(root, "remove", "--force", wt); err != nil {
			return err
		}
		return os.Remove(dir)
	}, nil
}

// DefaultBase не требует сети и не принимает рабочую ветку за базу при наличии origin.
func DefaultBase(root string) (string, error) {
	if HasRemote(root) {
		if name, err := run(root, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
			return strings.TrimPrefix(strings.TrimSpace(name), "origin/"), nil
		}
	}
	for _, base := range []string{"main", "master"} {
		if _, err := Resolve(root, StartPoint(root, base)); err == nil {
			return base, nil
		}
	}
	if !HasRemote(root) {
		if name, err := run(root, "symbolic-ref", "--short", "HEAD"); err == nil {
			return strings.TrimSpace(name), nil
		}
	}
	return "", errors.New("не удалось определить базовую ветку, укажи hz init --base <ветка>")
}

func CheckBase(root, base string) error {
	if base == "" || strings.HasPrefix(base, "-") || strings.HasPrefix(base, "origin/") {
		return errors.New("укажи имя базовой ветки без origin/")
	}
	if _, err := run(root, "check-ref-format", "refs/heads/"+base); err != nil {
		return fmt.Errorf("недопустимая базовая ветка %q", base)
	}
	return nil
}

// EnsureRunsIgnored использует общий для worktree файл исключений Git.
func EnsureRunsIgnored(root string, write bool) error {
	tracked, err := output(root, "ls-files", "--", "runs")
	if err != nil {
		return err
	}
	if len(tracked) > 0 {
		return errors.New("Git уже отслеживает runs. Проверь содержимое до запуска hz")
	}
	if _, err := run(root, "check-ignore", "-q", "--", "runs/"); err == nil {
		return nil
	}
	if !write {
		return errors.New("добавь /runs/ в исключения Git или выполни hz init")
	}
	path, err := run(root, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	path = strings.TrimSpace(path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = f.WriteString("\n/runs/\n")
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if _, err := run(root, "check-ignore", "-q", "--", "runs/"); err != nil {
		return errors.New("правила .gitignore переопределяют /runs/ в info/exclude")
	}
	return nil
}
