package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"hz/internal/git"
	"hz/internal/gitlab"
	"hz/internal/store"
)

func publishCmd(args []string) error {
	f := flag.NewFlagSet("hz publish", flag.ContinueOnError)
	confirm := f.Bool("confirm", false, "отправить проверенный черновик в GitLab")
	selection := f.String("selection", "", "текст черновика или выбранных комментариев в формате Base64URL")
	record := f.String("record", "", "JSON с результатами отправки через GitLab MCP")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 1 {
		return errors.New("hz publish [--confirm] [--selection данные] <id>")
	}
	e, err := openEnv()
	if err != nil {
		return err
	}
	task, err := e.load(f.Arg(0))
	if err != nil {
		return err
	}
	st := &task.State
	p := st.Publication
	if p == nil || st.Status != "waiting" || p.URL != "" {
		return errors.New("нет черновика на подтверждении")
	}
	if st.CodexComments {
		if *confirm {
			return errors.New("комментарии пишет исходная сессия Codex через GitLab MCP")
		}
		if st.SessionID != "" && os.Getenv("CODEX_THREAD_ID") != st.SessionID {
			return errors.New("вернись в сессию Codex, из которой запустил ревью")
		}
	}
	if *record != "" && (!st.CodexComments || *selection != "" || *confirm) {
		return errors.New("--record применяется отдельно для комментариев через Codex")
	}
	if *selection != "" {
		data, err := base64.RawURLEncoding.DecodeString(*selection)
		if err != nil {
			return err
		}
		var selected map[string]string
		if err := json.Unmarshal(data, &selected); err != nil {
			return err
		}
		if p.Kind == "gitlab.draft" {
			if strings.TrimSpace(selected["title"]) == "" {
				return errors.New("введи заголовок")
			}
			p.Title = "Draft: " + strings.TrimPrefix(selected["title"], "Draft: ")
			p.Body = selected["body"]
		} else {
			items := p.Comments[:0]
			for _, item := range p.Comments {
				if text, ok := selected[item.ID]; ok && !item.Sent && strings.TrimSpace(text) != "" {
					item.Body = text
					items = append(items, item)
				} else if item.Sent {
					items = append(items, item)
				}
			}
			if len(items) == 0 {
				return errors.New("выбери хотя бы один комментарий")
			}
			p.Comments = items
		}
	}
	if !*confirm && *record == "" {
		return json.NewEncoder(os.Stdout).Encode(p)
	}
	if f.Arg(0) != st.ID {
		return errors.New("для публикации укажи полный ID")
	}
	lock, err := os.OpenFile(task.Path("publish.lock"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("проверь предыдущую публикацию и publish.lock")
	}
	lock.Close()
	defer os.Remove(task.Path("publish.lock"))
	latest, err := e.load(st.ID)
	if err != nil {
		return err
	}
	if !latest.State.Updated.Equal(st.Updated) {
		return errors.New("черновик уже изменился")
	}
	if *record != "" {
		return recordComments(task, *record)
	}
	client, err := gitlab.Open(e.root, gitlabToken)
	if err != nil {
		return err
	}
	head, err := git.HEAD(st.Worktree)
	if err != nil || p.SHA != head {
		return errors.New("проверенный коммит изменился")
	}
	switch p.Kind {
	case "gitlab.draft":
		if st.MR != nil || st.Outcome != "converged" || st.Branch != "hz/"+st.ID {
			return errors.New("проверь ветку и итоги ревью")
		}
		if err := git.Push(e.root, head, st.Branch); err != nil {
			return err
		}
		url, err := client.Create(st.Branch, st.Base, p)
		if err != nil {
			return err
		}
		p.URL = url
	case "gitlab.comments":
		if st.MR == nil || st.MR.Head != head {
			return errors.New("версия MR не совпадает с проверенной")
		}
		for i, item := range p.Comments {
			if item.Sent {
				continue
			}
			if err := client.Comment(*st.MR, item); err != nil {
				return err
			}
			p.Comments[i].Sent = true
			if err := task.Save(); err != nil {
				return err
			}
		}
		p.URL = st.MR.URL
	default:
		return errors.New("неизвестное действие")
	}
	st.Status, st.Reason = "done", ""
	fmt.Println(p.URL)
	return task.Save()
}

// Комментарии уже отправлены через MCP. Сохраняем текст после каждого
// успешного ответа GitLab, чтобы при продолжении не дублировать обсуждения.
func recordComments(task *store.Run, path string) error {
	st := &task.State
	p := st.Publication
	var report struct {
		SHA  string            `json:"sha"`
		Sent map[string]string `json:"sent"`
		Done bool              `json:"done"`
	}
	if err := store.ReadJSON(path, &report); err != nil {
		return err
	}
	if p.Kind != "gitlab.comments" || st.MR == nil || report.SHA == "" || report.SHA != st.MR.Head || report.SHA != p.SHA {
		return errors.New("отчёт не соответствует проверенной версии MR")
	}
	if len(report.Sent) == 0 && !report.Done {
		return errors.New("укажи отправленные комментарии или заверши ревью")
	}
	comments := append([]store.Comment(nil), p.Comments...)
	sent := false
	for i, c := range comments {
		if body, ok := report.Sent[c.ID]; ok {
			if strings.TrimSpace(body) == "" || (c.Sent && c.Body != body) {
				return fmt.Errorf("проверь текст отправленного комментария %s", c.ID)
			}
			comments[i].Body, comments[i].Sent = body, true
			delete(report.Sent, c.ID)
		}
		sent = sent || comments[i].Sent
	}
	if len(report.Sent) != 0 {
		return errors.New("отчёт содержит неизвестные ID замечаний")
	}
	p.Comments = comments
	if report.Done {
		st.Status, st.Reason = "done", ""
		if sent {
			p.URL = st.MR.URL
		}
	}
	return task.Save()
}
