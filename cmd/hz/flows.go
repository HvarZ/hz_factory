package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"hz/internal/contract"
	"hz/internal/flows"
	"hz/internal/git"
	"hz/internal/gitlab"
	"hz/internal/store"
)

func listFlows(args []string) error {
	if len(args) > 1 {
		return errors.New("hz flows [name]")
	}
	if len(args) == 1 {
		d, err := flows.Read(args[0])
		if err == nil {
			fmt.Print(d.YAML)
		}
		return err
	}
	docs, err := flows.List()
	for _, d := range docs {
		if d.Error != "" {
			fmt.Printf("%s · %s\n", d.Name, d.Error)
			continue
		}
		fmt.Printf("%s · %v\n", d.Name, d.Data["title"])
	}
	return err
}

func (e *env) selectFlow(name string) (flows.Document, error) {
	doc, err := flows.Read(name)
	if err != nil {
		return doc, err
	}
	e.g, err = flows.Parse([]byte(doc.YAML))
	return doc, err
}
func (e *env) restore(task *store.Run) error {
	st := task.State
	if st.Flow == "" && st.FlowYAML == "" {
		g, err := flows.Parse([]byte(flows.Legacy))
		e.g = g
		return err
	}
	g, err := flows.Parse([]byte(st.FlowYAML))
	if err != nil {
		return err
	}
	if g.Name != st.Flow {
		return errors.New("saved graph name does not match the task")
	}
	e.g = g
	return nil
}

func submitCmd(args []string) error {
	f := flag.NewFlagSet("hz submit", flag.ContinueOnError)
	writer := f.String("writer", "", "originating chat connector")
	name := f.String("flow", "review", "flow")
	task := f.String("task", "", "task description from the writer session")
	packet := f.String("packet", "", "task packet in JSON")
	mr := f.String("mr", "", "Merge request URL")
	mrData := f.String("mr-data", "", "GitLab MCP JSON for review in the current writer session")
	if err := f.Parse(args); err != nil {
		return err
	}
	e, err := openEnv()
	if err != nil {
		return err
	}
	doc, err := e.selectFlow(*name)
	if err != nil {
		return err
	}
	c := flows.Writer(e.g)
	if *writer != "" && *writer != c.ID {
		return fmt.Errorf("flow %s uses %s as writer. Open that chat or change the writer in Flows", doc.Name, c.Name)
	}
	if *mrData != "" && strings.TrimSpace(os.Getenv(c.SessionEnv)) == "" {
		return fmt.Errorf("missing %s. Start the MR review in your %s chat with %s", c.SessionEnv, c.Name, c.Command)
	}
	p := store.Packet{Task: *task}
	if *packet != "" {
		if err := store.ReadJSON(*packet, &p); err != nil {
			return err
		}
		if len(p.Proofs) > 0 {
			return errors.New("automated submissions only accept checks from the project configuration")
		}
	}
	base := e.p.Base
	var origin *store.MR
	var before, head string
	if e.g.Source == "mr" {
		if *mr == "" || f.NArg() > 0 {
			return errors.New("specify --mr URL without local files")
		}
		var info gitlab.Info
		if *mrData != "" {
			remote, err := git.Origin(e.root)
			if err != nil {
				return err
			}
			info, err = gitlab.FromMCP(remote, *mr, *mrData)
			if err != nil {
				return err
			}
		} else {
			client, err := gitlab.Open(e.root, gitlabToken)
			if err != nil {
				return err
			}
			info, err = client.ReadMR(*mr)
			if err != nil {
				return err
			}
		}
		origin = &info.MR
		before, head, base = origin.Base, origin.Head, info.Target
		p.Task = strings.TrimSpace(fmt.Sprintf("MR !%d · %s\n\n%s\n\n%s", origin.IID, info.Title, info.Description, p.Task))
		if err := git.FetchMR(e.root, origin.IID, head, before); err != nil {
			return err
		}
	} else {
		if *mr != "" || *mrData != "" || strings.TrimSpace(p.Task) == "" {
			return errors.New("specify --task or --packet for local changes")
		}
		if git.HasRemote(e.root) {
			if err := git.Fetch(e.root, base); err != nil {
				return err
			}
		}
		before, err = git.Resolve(e.root, git.StartPoint(e.root, base))
		if err != nil {
			return err
		}
		parent, err := git.HEAD(e.root)
		if err != nil {
			return err
		}
		head, err = git.Snapshot(e.root, parent, f.Args())
		if err != nil {
			return err
		}
	}
	empty, err := git.SameTree(e.root, before, head)
	if err != nil {
		return err
	}
	if empty {
		return errors.New("empty diff. List modified files after --")
	}
	id := newID(p.Task)
	for i := 2; ; i++ {
		if _, err := os.Stat(e.root + "/runs/" + id); os.IsNotExist(err) {
			break
		} else if err != nil {
			return err
		}
		id = fmt.Sprintf("%s-%d", newID(p.Task), i)
	}
	branch, wt := "hz/"+id, worktreePath(e.root, id)
	if err := git.WorktreeAdd(e.root, wt, branch, head); err != nil {
		return err
	}
	run, err := store.Create(e.root, id, clip(firstLine(p.Task), 70), base, before, branch, wt, p)
	if err != nil {
		return err
	}
	st := &run.State
	st.Writer = c.ID
	st.Status, st.Flow, st.FlowYAML, st.External, st.MR = "review", doc.Name, doc.YAML, true, origin
	if *mrData != "" {
		st.SessionComments = true
		st.CodexComments = c.ID == "codex"
		st.SessionID = os.Getenv(c.SessionEnv)
	}
	if err := run.Save(); err != nil {
		return err
	}
	registerProject(e.root)
	fmt.Println("Task", id, "·", doc.Name)
	return reviewCmd(e, run)
}

func nextCmd(args []string) error {
	f := flag.NewFlagSet("hz next", flag.ContinueOnError)
	report := f.String("report", "", "writer report in JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() == 0 {
		return errors.New("hz next [--report file] <id> [files...]")
	}
	e, err := openEnv()
	if err != nil {
		return err
	}
	task, err := e.load(f.Arg(0))
	if err != nil {
		return err
	}
	if err := e.restore(task); err != nil {
		return err
	}
	st := &task.State
	if !st.External || st.PendingWriter == "" || st.Status != "waiting" || st.MR != nil {
		return errors.New("task is not waiting for writer changes")
	}
	if _, busy := cyclePID(task); busy {
		return errors.New("review already running")
	}
	var rep contract.Report
	if *report != "" {
		if err := store.ReadJSON(*report, &rep); err != nil {
			return err
		}
	}
	before, err := git.HEAD(st.Worktree)
	if err != nil {
		return err
	}
	head, err := git.Snapshot(e.root, before, f.Args()[1:])
	if err != nil {
		return err
	}
	if head == before && len(rep.Declined) == 0 {
		return errors.New("no fixes or explanation from the writer")
	}
	r, err := e.runner(task)
	if err != nil {
		return err
	}
	if err := r.Returned(before, rep, func() error { return git.Advance(st.Worktree, head) }); err != nil {
		return err
	}
	return reviewCmd(e, task)
}

func printHandoff(task *store.Run) error {
	st := task.State
	var ledger json.RawMessage
	if err := store.ReadJSON(task.Path("ledger.json"), &ledger); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"id": st.ID, "status": st.Status, "outcome": st.Outcome, "reason": st.Reason, "pending_writer": st.PendingWriter, "round": st.Round, "ledger": ledger, "publication": st.Publication, "answer": st.Answer, "mr": st.MR, "session_comments": st.ChatComments(), "writer": st.WriterID(), "codex_comments": st.CodexComments})
}
