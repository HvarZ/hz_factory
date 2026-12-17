package git

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentReviewCopies(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if _, err := run(root, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-qm", "initial", "--allow-empty"); err != nil {
		t.Fatal(err)
	}
	sha, err := HEAD(root)
	if err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	if err := WorktreeAdd(root, linked, "test", sha); err != nil {
		t.Fatal(err)
	}
	var ready, done sync.WaitGroup
	const workers = 6
	ready.Add(workers)
	for i := range workers {
		dir := []string{root, linked}[i%2]
		done.Go(func() {
			wt, cleanup, err := ReviewCopy(dir, sha)
			ready.Done()
			if err != nil {
				t.Error(err)
				return
			}
			if actual, err := HEAD(wt); err != nil || actual != sha {
				t.Errorf("HEAD %q, %v", actual, err)
			}
			ready.Wait()
			if err := cleanup(); err != nil {
				t.Error(err)
			}
		})
	}
	done.Wait()
	list, err := run(root, "worktree", "list", "--porcelain")
	if err != nil || strings.Count(list, "worktree ") != 2 {
		t.Fatalf("остаток временных копий: %s %v", list, err)
	}
}
