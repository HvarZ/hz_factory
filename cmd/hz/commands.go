package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	hz "hz"
	"hz/internal/flows"
	"hz/internal/git"
	"hz/internal/graph"
	"hz/internal/harness"
	"hz/internal/runner"
	"hz/internal/store"
)

func list() error {
	e, err := openEnv()
	if err != nil {
		return err
	}
	runs := store.List(e.root)
	if len(runs) == 0 {
		fmt.Printf("No tasks yet. Run hz flows to choose a review.\n")
		return nil
	}
	id := func(st store.State) string { return st.ID + "  " + e.t.dim(clip(st.Title, 44)) }

	var waiting, going, done []string
	for _, r := range runs {
		st := r.State
		switch st.Status {
		case "waiting":
			action := "hz review " + st.ID
			if st.Outcome == "exhausted" && st.PendingWriter == "" && st.Publication == nil {
				action += " · hz finish " + st.ID
			}
			waiting = append(waiting, fmt.Sprintf("  ⏸ %s  %s  %s  %s", e.t.yellow(id(st)), "needs a decision", e.t.dim(clip(st.Reason, 30)), e.t.dim(action)))
		case "writing":
			waiting = append(waiting, fmt.Sprintf("  ✎ %s  %s  %s  %s", e.t.yellow(id(st)), "writing      ", e.t.dim(clip(st.Reason, 30)), e.t.dim("hz review "+id(st))))
		case "taken":
			waiting = append(waiting, fmt.Sprintf("  ✎ %s  assigned to you  %s", e.t.yellow(id(st)), e.t.dim("hz finish "+st.ID)))
		case "review":
			going = append(going, fmt.Sprintf("  ● %s  %s  cycle %d of %d  %s", id(st), "in review", st.Round, st.MaxRounds, e.t.dim("hz attach "+id(st))))
		case "done":
			done = append(done, fmt.Sprintf("  ✓ %s  %s", e.t.green(id(st)), doneLabel(st)))
		case "cancelled":
			done = append(done, fmt.Sprintf("  %s  cancelled", e.t.dim("✕ "+id(st))))
		}
	}
	fmt.Printf("TASKS · %s\n", filepath.Base(e.root))
	for _, g := range []struct {
		title string
		rows  []string
	}{{"NEEDS YOU", waiting}, {"IN PROGRESS", going}, {"COMPLETED", done}} {
		if len(g.rows) > 0 {
			fmt.Printf("\n%s\n%s\n", e.t.dim(g.title), strings.Join(g.rows, "\n"))
		}
	}
	fmt.Printf("\n  %s\n", e.t.dim("available flows: hz flows"))
	return nil
}

func validateCmd(args []string) error {
	if len(args) != 1 {
		return errors.New("hz validate <graph.yaml>")
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	g, err := graph.Load(b)
	if err != nil {
		return err
	}
	ps := g.Validate(hz.FS)
	for _, p := range ps {
		fmt.Printf("✕ %s\n", p)
	}
	if len(ps) > 0 {
		return fmt.Errorf("%s: %d problems", args[0], len(ps))
	}
	fmt.Printf("✓ %s: %d nodes, %d edges\n", args[0], len(g.Nodes), len(g.Edges))
	return nil
}

// Задачи с одинаковым ID из разных репозиториев могут идти одновременно.
func worktreePath(root, id string) string {
	return filepath.Join(stateHome(), "worktrees", projectKey(root), id)
}

func newCmd(args []string) error {
	flow := "fix-and-review"
	if len(args) >= 2 && args[0] == "--flow" {
		flow, args = args[1], args[2:]
	}
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return errors.New("hz new <key or description>: Jira issue, text or file path")
	}
	e, err := openEnv()
	if err != nil {
		return err
	}
	doc, err := e.selectFlow(flow)
	if err != nil {
		return err
	}
	writer := e.g.Nodes[e.g.Entries["write"]]
	if writer == nil || writer.Session != "persistent" || e.g.Nodes[e.g.Entries["review"]].Kind != "gate" {
		return errors.New("hz new requires a writer and a gate on submission. Use hz submit for existing changes")
	}
	c := flows.Writer(e.g)
	if !c.Terminal {
		return fmt.Errorf("start %s in your %s chat with %s %s", flow, c.Name, c.Command, flow)
	}
	if _, err := c.Binary(); err != nil {
		return fmt.Errorf("%s: %w", c.Name, err)
	}
	task := args[0]
	if b, err := os.ReadFile(args[0]); err == nil {
		task = string(b)
	}
	task = strings.TrimSpace(task)
	if jiraKey(task) {
		e.t.print("%s", e.t.dim("The workers only have the Jira key. Add a task description."))
		if d := e.t.line("Describe the task in one line (leave blank to skip)"); d != "" {
			task += "\n\n" + d
		}
	}
	packet := e.t.packet()
	packet.Task = task
	if git.HasRemote(e.root) {
		if err := git.Fetch(e.root, e.p.Base); err != nil {
			return err
		}
	}
	id := newID(task)
	branch, wt := "hz/"+id, worktreePath(e.root, id)
	e.t.print("▲ %s · branch %s", filepath.Base(e.root), branch)
	if err := git.WorktreeAdd(e.root, wt, branch, git.StartPoint(e.root, e.p.Base)); err != nil {
		return err
	}
	baseSHA, err := git.HEAD(wt)
	if err != nil {
		return err
	}
	run, err := store.Create(e.root, id, clip(firstLine(task), 70), e.p.Base, baseSHA, branch, wt, packet)
	if err != nil {
		return err
	}
	run.State.Writer = c.ID
	run.State.Flow, run.State.FlowYAML = doc.Name, doc.YAML
	if err := run.Save(); err != nil {
		return err
	}
	registerProject(e.root)
	r, err := e.runner(run)
	if err != nil {
		return err
	}
	signal.Ignore(os.Interrupt) // в терминале writer Ctrl-C — его дело
	err = r.StartWriter(context.Background())
	signal.Reset(os.Interrupt)
	if err != nil {
		return err
	}
	if run.State.SessionID == "" {
		e.t.print("✕ Writer session not found. Run hz attach to open a session before automated fixes can start")
	} else {
		e.t.dimf("session %s", run.State.SessionID)
	}
	return reviewCmd(e, run)
}

var keyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]+-\d+$`)

func jiraKey(s string) bool { return keyRe.MatchString(strings.TrimSpace(s)) }

func reviewCmd(e *env, run *store.Run) error {
	st := run.State
	if st.Status == "done" || st.Status == "cancelled" {
		return reportCmd(e, run)
	}
	if pid, running := cyclePID(run); running {
		return fmt.Errorf("review already running in another terminal (PID %d): hz stop %s", pid, st.ID)
	}
	if err := os.WriteFile(run.Path("cycle.pid"), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return err
	}
	defer os.Remove(run.Path("cycle.pid"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-sig:
		}
		cancel()
		e.t.print("%s", e.t.yellow("⚠ Stopped. Run hz review "+st.ID+" to resume"))
	}()

	r, err := e.runner(run)
	if err != nil {
		return err
	}
	started := time.Now()
	handoff := !st.External && (st.Status == "writing" || st.Status == "taken")
	e.t.dimf("cycle %d of %d · review runs automatically until a decision is needed", st.Round, st.MaxRounds)
	if err := r.Cycle(ctx, handoff); errors.Is(err, context.Canceled) {
		return nil
	} else if err != nil {
		return err
	}
	if st.External {
		return printHandoff(run)
	}
	return e.finish(run, started)
}

func doneLabel(st store.State) string {
	if st.Outcome == "manual" {
		return st.Reason
	}
	return "done"
}

// finish печатает итог: состояние задачи и итоги ревью.
func (e *env) finish(run *store.Run, started time.Time) error {
	st := run.State
	r, err := runner.New(run, e.g, runner.Deps{Assets: hz.FS})
	if err != nil {
		return err
	}
	rep := r.Report()
	switch st.Status {
	case "done":
		e.t.print("%s", e.t.green(fmt.Sprintf("▲ %s · cycles: %d · %s", doneLabel(st), rep.Rounds, human(time.Since(started)))))
		e.t.report(rep.Lines())
		e.t.dimf("branch %s · worktree %s ", st.Branch, st.Worktree)
	case "waiting":
		e.t.print("%s", e.t.yellow("⚠ Needs a decision: "+st.Reason))
		e.t.report(rep.Lines())
		if st.Publication != nil {
			e.t.dimf("preview draft: hz publish %s", st.ID)
			return nil
		}
		e.t.dimf("reply: hz review %s", st.ID)
	case "writing":
		e.t.dimf("deferred · submit later: hz review %s", st.ID)
	case "taken":
		e.t.dimf("assigned to you · edit: hz attach %s · submit: hz review %s", st.ID, st.ID)
		e.t.dimf("finish manually: hz finish %s", st.ID)
	}
	return nil
}

func attachCmd(e *env, run *store.Run) error {
	if run.State.External {
		return errors.New("return to the original writer session")
	}
	st := &run.State
	if pid, running := cyclePID(run); running {
		return fmt.Errorf("review running in another terminal (PID %d). First run hz stop %s", pid, st.ID)
	}
	c, err := harness.Lookup(st.WriterID())
	if err != nil {
		return err
	}
	if !c.Terminal {
		return fmt.Errorf("return to your %s chat", c.Name)
	}
	adapter, err := c.New()
	if err != nil {
		return err
	}
	signal.Ignore(os.Interrupt)
	terminal := adapter.(harness.Terminal)
	_, err = terminal.Interactive(harness.Spec{Worktree: st.Worktree, Session: st.SessionID})
	signal.Reset(os.Interrupt)
	if err != nil {
		return err
	}
	sess, err := terminal.FindSession(st.Worktree)
	if err != nil {
		return err
	}
	if sess != st.SessionID {
		st.SessionID = sess
		if err := run.Save(); err != nil {
			return err
		}
	}
	switch st.Status {
	case "writing", "taken":
		e.t.dimf("submit for review: hz review %s", st.ID)
	default:
		e.t.dimf("resume review: hz review %s", st.ID)
	}
	return nil
}

func stopCmd(e *env, run *store.Run) error {
	pid, running := cyclePID(run)
	if !running {
		return fmt.Errorf("review stopped. Run hz review %s to resume", run.State.ID)
	}
	syscall.Kill(pid, syscall.SIGINT)
	e.t.dimf("▲ Stopping review in process %d. Run hz review %s to resume", pid, run.State.ID)
	return nil
}

func finishCmd(e *env, run *store.Run) error {
	if pid, running := cyclePID(run); running {
		return fmt.Errorf("review still running (PID %d). Reply in its terminal", pid)
	}
	r, err := runner.New(run, e.g, runner.Deps{Assets: hz.FS})
	if err != nil {
		return err
	}
	if err := r.Finish(); err != nil {
		return err
	}
	e.t.print("%s · %s · findings saved", run.State.ID, doneLabel(run.State))
	return nil
}

func abortCmd(e *env, run *store.Run) error {
	if pid, running := cyclePID(run); running {
		syscall.Kill(pid, syscall.SIGINT)
		time.Sleep(700 * time.Millisecond)
	}
	run.State.Status, run.State.Reason = "cancelled", "cancelled by user"
	if err := run.Save(); err != nil {
		return err
	}
	e.t.dimf("cancelled · kept branch %s and worktree %s", run.State.Branch, run.State.Worktree)
	return nil
}

func reportCmd(e *env, run *store.Run) error {
	r, err := runner.New(run, e.g, runner.Deps{Assets: hz.FS})
	if err != nil {
		return err
	}
	st := run.State
	status := st.Status
	if status == "done" && st.Outcome == "manual" {
		status = st.Reason
	}
	e.t.print("%s  %s  %s  cycle %d of %d", st.ID, status, clip(st.Title, 50), st.Round, st.MaxRounds)
	e.t.report(r.Report().Lines())
	return nil
}
