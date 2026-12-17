package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"hz/internal/asks"
	"hz/internal/store"
)

func TestFinishAfterLimit(t *testing.T) {
	for _, status := range []string{"taken", "waiting"} {
		t.Run(status, func(t *testing.T) {
			_, root, write, gitCmd := submitFixture(t)
			const id = "20261216-1200-test"
			task, err := store.Create(root, id, "Тест", "main", "", "hz/test", root, store.Packet{})
			if err != nil {
				t.Fatal(err)
			}
			task.State.External = true
			task.State.Round, task.State.Status, task.State.Outcome = 6, status, "exhausted"
			if err := task.Save(); err != nil {
				t.Fatal(err)
			}
			// Задача из предыдущей версии с тремя вариантами ответа.
			q, err := asks.Load(task.Path("asks.json"))
			if err != nil {
				t.Fatal(err)
			}
			a := q.Add(asks.Ask{Kind: "exhausted", Options: []string{"Ещё круги (+2)", "Взять на себя", "Отменить задачу"}})
			want := "Завершить вручную"
			if status == "taken" {
				want = "Взять на себя"
				q.Answer(a.ID, want)
			}
			if err := q.Save(); err != nil {
				t.Fatal(err)
			}
			const ledger = `[{"id":"review-r6-1","severity":"blocker","state":"open"}]`
			write(task.Path("ledger.json"), ledger)
			before := gitCmd("status", "--porcelain")
			head := gitCmd("rev-parse", "HEAD")
			if err := run([]string{"finish", id}); err != nil {
				t.Fatal(err)
			}
			saved, err := store.Load(root, id)
			if err != nil {
				t.Fatal(err)
			}
			if st := saved.State; st.Status != "done" || st.Outcome != "manual" || st.Round != 6 || st.Publication != nil {
				t.Fatalf("состояние: %+v", st)
			}
			q, err = asks.Load(task.Path("asks.json"))
			if err != nil || len(q.Open()) != 0 || len(q.Asks) != 1 || q.Asks[0].Answer != want {
				t.Fatalf("ответ: %+v, %v", q, err)
			}
			if err := run([]string{"finish", id}); err != nil {
				t.Fatal(err)
			}
			again, err := store.Load(root, id)
			if err != nil || !again.State.Updated.Equal(saved.State.Updated) {
				t.Fatalf("повторное завершение изменило задачу: %v", err)
			}
			if b, err := os.ReadFile(task.Path("ledger.json")); err != nil || string(b) != ledger {
				t.Fatalf("реестр изменился: %s, %v", b, err)
			}
			if gitCmd("status", "--porcelain") != before || gitCmd("rev-parse", "HEAD") != head {
				t.Fatal("изменилось состояние git")
			}
		})
	}
}

func TestAttachSavesDiscoveredSession(t *testing.T) {
	root, wt, home := t.TempDir(), t.TempDir(), t.TempDir()
	run, err := store.Create(root, "20261208-1200-test", "Тест", "main", "", "hz/test", wt, store.Packet{})
	if err != nil {
		t.Fatal(err)
	}
	// Поддельный CLI завершается без обращения к модели.
	t.Setenv("HZ_CODEX", "true")
	t.Setenv("CODEX_HOME", home)
	if err := os.Mkdir(filepath.Join(home, "sessions"), 0755); err != nil {
		t.Fatal(err)
	}
	metadata := map[string]any{"payload": map[string]string{"id": "new-session", "cwd": wt}}
	// FindSession читает только первую строку JSONL.
	data, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "sessions", "rollout-test.jsonl"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := attachCmd(&env{t: &term{}}, run); err != nil {
		t.Fatal(err)
	}
	saved, err := store.Load(root, run.State.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.State.SessionID != "new-session" {
		t.Fatalf("сохранён ID %q", saved.State.SessionID)
	}
}
