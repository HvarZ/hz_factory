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
	_, err := run(root, "worktree", "add", "-q", path, "-b", branch, start)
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
	if _, err := run(root, "worktree", "add", "--detach", "-q", wt, sha); err != nil {
		return "", nil, errors.Join(err, os.RemoveAll(dir))
	}
	return wt, func() error {
		if _, err := run(root, "worktree", "remove", "--force", wt); err != nil {
			return err
		}
		return os.Remove(dir)
	}, nil
}
