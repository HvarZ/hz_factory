package git

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func Resolve(dir, ref string) (string, error) {
	v, err := run(dir, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	return strings.TrimSpace(v), err
}

// Snapshot фиксирует только выбранные файлы относительно parent через временный индекс.
// Рабочее дерево и индекс открытого Codex остаются нетронутыми.
func Snapshot(root, parent string, files []string) (string, error) {
	if len(files) == 0 {
		return parent, nil
	}
	dir, err := os.MkdirTemp("", "hz-index-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	index := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+filepath.Join(dir, "index"), "GIT_LITERAL_PATHSPECS=1")
		b, err := cmd.Output()
		if e, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("git %s: %s", args[0], e.Stderr)
		}
		return strings.TrimSpace(string(b)), err
	}
	for _, file := range files {
		if !filepath.IsLocal(file) || filepath.Clean(file) != file || file == "." || file == "runs" || strings.HasPrefix(file, "runs/") || file == "hz.yaml" || strings.HasPrefix(file, ".git/") {
			return "", fmt.Errorf("specify a single file relative to the project root: %q", file)
		}
		st, err := os.Lstat(filepath.Join(root, file))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err == nil && st.IsDir() {
			return "", fmt.Errorf("list individual files in %s", file)
		}
	}
	if _, err := index("read-tree", parent); err != nil {
		return "", err
	}
	if _, err := index(append([]string{"add", "-A", "--"}, files...)...); err != nil {
		return "", err
	}
	tree, err := index("write-tree")
	if err != nil {
		return "", err
	}
	was, err := index("rev-parse", parent+"^{tree}")
	if err != nil {
		return "", err
	}
	if tree == was {
		return parent, nil
	}
	return index("commit-tree", tree, "-p", parent, "-m", "hz: writer changes")
}
func Advance(dir, sha string) error {
	_, err := run(dir, "merge", "--ff-only", "--quiet", sha)
	return err
}
func Origin(root string) (string, error) {
	s, err := run(root, "remote", "get-url", "origin")
	return strings.TrimSpace(s), err
}
func FetchMR(root string, iid int, head, base string) error {
	if _, err := run(root, "fetch", "-q", "origin", fmt.Sprintf("refs/merge-requests/%d/head", iid)); err != nil {
		return err
	}
	if sha, err := Resolve(root, "FETCH_HEAD"); err != nil || sha != head {
		return errors.New("MR changed during download. Try again")
	}
	_, err := Resolve(root, base)
	return err
}
func Push(root, sha, branch string) error {
	_, err := run(root, "push", "origin", sha+":refs/heads/"+branch)
	return err
}

func SameTree(root, base, head string) (bool, error) {
	out, err := output(root, "diff", "--name-only", base+"..."+head)
	return len(out) == 0, err
}
