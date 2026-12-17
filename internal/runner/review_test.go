package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"hz/internal/asks"
	"hz/internal/contract"
	"hz/internal/git"
	"hz/internal/harness"
	"hz/internal/store"
)

func TestFencedBlockerReachesWriter(t *testing.T) {
	fx := newFixture(t, "review")
	fx.fake.add("review.codex", approve())
	fx.fake.add("review.astra", approve(), approve())
	fx.fake.add("review.opencode", func(ctx context.Context, sp harness.Spec) (harness.Result, error) {
		r, err := reviewed(nil, blocker("blocked"))(ctx, sp)
		r.Text = "```json\n" + r.Text + "\n```"
		return r, err
	})
	id := "review.opencode-r1-1"
	fx.fake.add("writer", fixes(id))
	fx.fake.add("review.codex", approve())
	fx.fake.add("review.opencode", reviewed([]contract.Prev{{ID: id, Status: "fixed"}}))
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	if len(fx.ledger()) != 1 || len(fx.fake.called("writer")) != 1 || fx.status() != "done" {
		t.Fatalf("потерян блокер: %+v", fx.ledger())
	}
	var reviews map[string]contract.Verdict
	if err := store.ReadJSON(filepath.Join(fx.fake.called("writer")[0].Dir, "in", "reviews.json"), &reviews); err != nil || len(reviews) != 3 || len(reviews["review.opencode"].Issues) != 1 {
		t.Fatalf("вердикты: %+v, %v", reviews, err)
	}
}

func TestCancelDispute(t *testing.T) {
	fx := newFixture(t, "review")
	id := "review.codex-r1-1"
	fx.fake.add("review.codex", reviewed(nil, blocker("x")), reviewed([]contract.Prev{{ID: id, Status: "still_disputed", Comment: "y"}}), reviewed([]contract.Prev{{ID: id, Status: "still_disputed"}}))
	fx.fake.add("review.astra", approve(), approve(), approve())
	fx.fake.add("review.opencode", approve(), approve(), approve())
	fx.fake.add("writer", declines(id, "z"), declines(id, "z"))
	fx.answers = []string{"Отменить задачу"}
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	if fx.status() != "cancelled" {
		t.Errorf("status=%s reason=%s, open questions=%d", fx.status(), fx.run.State.Reason, len(fx.openAsks()))
	}
}

func TestReviewerRetryPreservesWriterFiles(t *testing.T) {
	fx := newFixture(t, "review")
	prior := filepath.Join(fx.wt, "prior.txt")
	if err := os.WriteFile(prior, []byte("pending"), 0644); err != nil {
		t.Fatal(err)
	}
	fx.fake.add("review.codex", func(ctx context.Context, sp harness.Spec) (harness.Result, error) {
		if err := os.WriteFile(filepath.Join(sp.Worktree, "reviewer.txt"), []byte("review"), 0644); err != nil {
			return harness.Result{}, err
		}
		return approve()(ctx, sp)
	})
	fx.fake.add("review.codex", approve())
	fx.fake.add("review.astra", approve())
	fx.fake.add("review.opencode", approve())
	if err := fx.cycle(false); err != nil {
		t.Fatal(err)
	}
	calls := fx.fake.called("review.codex")
	if len(calls) != 2 || calls[0].Worktree == calls[1].Worktree || calls[0].Worktree == fx.fake.called("review.opencode")[0].Worktree {
		t.Fatal("нужны отдельные копии для каждой попытки")
	}
	for _, sp := range fx.fake.calls {
		if _, err := os.Stat(sp.Worktree); !os.IsNotExist(err) {
			t.Fatalf("остался worktree %s", sp.Worktree)
		}
	}
	if _, err := os.Stat(prior); err != nil {
		t.Errorf("prior file lost: %s", err)
	}
}

func TestSessionSavedWithoutDiff(t *testing.T) {
	fx := newFixture(t, "writing")
	fx.run.State.SessionID = ""
	gitCmd(t, fx.wt, "reset", "--hard", "main")
	r := fx.runner()
	if err := r.StartWriter(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := r.Cycle(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	run, err := store.Load(fx.root, fx.id)
	if err != nil {
		t.Fatal(err)
	}
	if run.State.SessionID != "sess-1" {
		t.Errorf("in memory=%q, on disk=%q", fx.run.State.SessionID, run.State.SessionID)
	}
}

func TestBaseBehindRemote(t *testing.T) {
	fx := newFixture(t, "writing")
	gitCmd(t, fx.root, "remote", "add", "origin", fx.root)
	gitCmd(t, fx.root, "update-ref", "refs/remotes/origin/main", "hz/x")
	base := "main"
	wt := filepath.Join(t.TempDir(), "test")
	if err := git.WorktreeAdd(fx.root, wt, "hz/empty", git.StartPoint(fx.root, base)); err != nil {
		t.Fatal(err)
	}
	sha, err := git.HEAD(wt)
	if err != nil {
		t.Fatal(err)
	}
	fx.run, err = store.Create(fx.root, fx.id, "Пустая задача", base, sha, "hz/empty", wt, store.Packet{})
	if err != nil {
		t.Fatal(err)
	}
	if err = fx.cycle(true); err != nil {
		t.Fatal(err)
	}
	if fx.run.State.BaseSHA != sha || len(fx.run.State.Steps) != 0 {
		t.Fatal("в дифф попали чужие изменения")
	}
}

func TestInvalidReviewerOutputStopsTriage(t *testing.T) {
	fx := newFixture(t, "review")
	fx.fake.add("review.codex", reviewed(nil, blocker("ошибка")))
	fx.fake.add("review.astra", approve())
	fx.fake.add("review.opencode", approve())
	r := fx.runner()
	ctx := context.Background()
	for range 2 {
		if err := r.runAll(ctx, r.ready()); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := fx.run.Last("review.codex")
	b, _ := fx.run.Last("review.opencode")
	head, err := git.HEAD(fx.wt)
	if err != nil || a.ReviewSHA != head || b.ReviewSHA != head {
		t.Fatalf("разные коммиты: %s %s %s %v", a.ReviewSHA, b.ReviewSHA, head, err)
	}
	path := fx.run.Path(b.Dir, "output.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "{", "{}"} {
		if bad != "" {
			if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := fx.cycle(false); err == nil || !strings.Contains(err.Error(), path) || fx.status() == "done" || len(fx.ledger()) != 0 {
			t.Fatalf("триаж принял %q или частично обновил реестр: %v, %s, %+v", bad, err, fx.status(), fx.ledger())
		}
		if len(fx.runner().Report().Warnings) == 0 {
			t.Fatal("отчёт скрыл ошибку чтения")
		}
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	fx.fake.add("writer", fixes("review.codex-r1-1"))
	fx.fake.add("review.codex", reviewed([]contract.Prev{{ID: "review.codex-r1-1", Status: "fixed"}}))
	fx.fake.add("review.astra", approve())
	fx.fake.add("review.opencode", approve())
	if err := fx.cycle(false); err != nil || fx.status() != "done" || len(fx.ledger()) != 1 {
		t.Fatalf("после восстановления: %s, %v", fx.status(), err)
	}
}

func TestFinishRejectsUnrelatedStates(t *testing.T) {
	for _, tc := range []struct {
		name string
		st   store.State
		ask  string
	}{
		{"review", store.State{Status: "review"}, ""},
		{"writer", store.State{Status: "waiting", PendingWriter: "writer"}, ""},
		{"cancelled", store.State{Status: "cancelled", Outcome: "exhausted"}, ""},
		{"converged", store.State{Status: "done", Outcome: "converged"}, ""},
		{"publication", store.State{Status: "waiting", Publication: &store.Publication{}}, ""},
		{"mr", store.State{Status: "taken", MR: &store.MR{}}, ""},
		{"dispute", store.State{Status: "waiting", Outcome: "exhausted"}, "dispute"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := &store.Run{Dir: t.TempDir(), State: tc.st}
			q := &asks.Queue{}
			if tc.ask != "" {
				q.Add(asks.Ask{Kind: tc.ask})
			}
			r := &Runner{run: task, asks: q}
			if err := r.Finish(); err == nil || task.State.Status != tc.st.Status || task.State.Outcome != tc.st.Outcome || !task.State.Updated.IsZero() {
				t.Fatalf("неожиданное завершение: %+v, %v", task.State, err)
			}
		})
	}
}

func TestCancelSystemQuestions(t *testing.T) {
	fx := newFixture(t, "review")
	for _, a := range []asks.Ask{
		disputeAsk(Remark{ID: "unknown"}, fx.wt),
		exhaustedAsk(nil, &fx.run.State),
		{Kind: "failed", Options: []string{"повторить", "отменить"}},
		{Kind: "guard", Options: []string{"повторить", "отменить"}},
	} {
		fx.run.State.Status = "waiting"
		r := fx.runner()
		cancel := slices.IndexFunc(a.Options, func(option string) bool { return a.Action(option) == "cancel" })
		if cancel < 0 {
			t.Fatalf("нет варианта отмены для %s", a.Kind)
		}
		stop, err := r.apply(a, a.Options[cancel])
		if !stop || err != nil || fx.status() != "cancelled" || len(r.force) > 0 {
			t.Errorf("%s: %v, %v, %s", a.Kind, stop, err, fx.status())
		}
	}
}

func TestReviewerCleanupOnCancellation(t *testing.T) {
	fx := newFixture(t, "review")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx.fake.add("review.codex", func(ctx context.Context, sp harness.Spec) (harness.Result, error) {
		cancel()
		return harness.Result{}, ctx.Err()
	})
	if err := fx.runner().runAll(ctx, []activation{{node: "review.codex"}}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	wt := fx.fake.called("review.codex")[0].Worktree
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("временный каталог остался: %s", wt)
	}
}

func TestOutputWriteFailureDoesNotRerunWriter(t *testing.T) {
	fx := newFixture(t, "review")
	fx.fake.add("review.codex", reviewed(nil, blocker("ошибка")))
	fx.fake.add("review.astra", approve())
	fx.fake.add("review.opencode", approve())
	fx.fake.add("writer", func(ctx context.Context, sp harness.Spec) (harness.Result, error) {
		if err := os.Mkdir(filepath.Join(sp.Dir, "output.json"), 0700); err != nil {
			return harness.Result{}, err
		}
		return fixes("review.codex-r1-1")(ctx, sp)
	})
	if err := fx.cycle(false); err == nil || !strings.Contains(err.Error(), "output.json") || len(fx.fake.called("writer")) != 1 || fx.status() == "done" {
		t.Fatalf("ошибка записи потеряна или writer запущен ещё раз: %v", err)
	}
}
