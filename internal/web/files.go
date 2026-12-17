package web

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	hz "hz"
	"hz/internal/asks"
	"hz/internal/contract"
	"hz/internal/events"
	"hz/internal/flows"
	"hz/internal/runner"
	"hz/internal/store"
)

func (s Repository) ids() ([]string, error) {
	f, err := s.Root.Open("runs")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	var ids []string
	for _, e := range entries {
		if e.IsDir() && store.ValidID(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	slices.Sort(ids)
	return ids, err
}

func readJSON(dir *os.Root, name string, dst any) error {
	data, err := dir.ReadFile(name)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

// Корень каждой задачи ограничивает доступ к файлам даже при наличии символьных ссылок.
func (s Repository) open(id string) (run, error) {
	if !store.ValidID(id) {
		return run{}, fs.ErrNotExist
	}
	path := "runs/" + id
	info, err := s.Root.Lstat(path)
	if err != nil {
		return run{}, err
	}
	if !info.IsDir() {
		return run{}, fs.ErrNotExist
	}
	dir, err := s.Root.OpenRoot(path)
	if err != nil {
		return run{}, err
	}
	item := run{dir: dir, repo: s}
	if err := readJSON(dir, "state.json", &item.state); err != nil {
		dir.Close()
		return run{}, err
	}
	if item.state.ID != id {
		dir.Close()
		return run{}, fs.ErrInvalid
	}
	return item, nil
}

type summary struct {
	Flow          string    `json:"flow,omitempty"`
	Repo          string    `json:"repo"`
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	Description   string    `json:"description"`
	Status        string    `json:"status"`
	Outcome       string    `json:"outcome,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	PendingWriter string    `json:"pending_writer,omitempty"`
	Active        []string  `json:"active,omitempty"`
	Round         int       `json:"round"`
	Updated       time.Time `json:"updated"`
}

// Пути берём только из конфигурации сервера. Значения из state.json
// могут содержать произвольный текст и в команды не попадают.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func binary() string {
	exe, err := os.Executable()
	if err != nil {
		exe = "hz"
	}
	return exe
}

func (repo Repository) command() string {
	exe := binary()
	if repo.Name == "" {
		if exe == filepath.Join(repo.Root.Name(), "hz") {
			return "./hz"
		}
		return "hz"
	}
	return "cd " + shellQuote(repo.Root.Name()) + " && " + shellQuote(exe)
}

func (s server) list(w http.ResponseWriter, r *http.Request) {
	rows := []summary{}
	var warnings []string
	type project struct {
		Name    string `json:"name"`
		Label   string `json:"label,omitempty"`
		Parent  string `json:"parent,omitempty"`
		Command string `json:"command"`
	}
	projects := []project{}
	var localName string
	for _, repo := range s.repos() {
		if repo.Root == nil {
			warnings = append(warnings, repo.Name+" is unavailable. Check the path and restart the server.")
			continue
		}
		if repo.Name == "" {
			localName = filepath.Base(repo.Root.Name())
		}
		p := project{Name: repo.Name, Label: repo.Label, Command: repo.command()}
		if repo.Label != "" {
			p.Parent = filepath.Base(filepath.Dir(repo.Root.Name()))
		}
		projects = append(projects, p)
		display := cmp.Or(repo.Label, repo.Name, localName)
		ids, err := repo.ids()
		if err != nil {
			warnings = append(warnings, display+" · Could not open the runs directory")
			continue
		}
		for _, id := range ids {
			item, err := repo.open(id)
			if err != nil {
				warnings = append(warnings, display+" · Could not read "+id+"/state.json")
				continue
			}
			st := item.state
			item.dir.Close()
			title, desc, _ := strings.Cut(strings.TrimSpace(st.Packet.Task), "\n")
			if title == "" {
				title = st.Title
			}
			row := summary{
				Flow: st.Flow, Repo: repo.Name, ID: id, Title: events.Clip(strings.TrimPrefix(title, "# "), 120),
				Description: events.Clip(desc, 200), Status: st.Status, Outcome: st.Outcome,
				Reason: st.Reason, PendingWriter: st.PendingWriter, Round: st.Round, Updated: st.Updated,
			}
			for _, step := range st.Steps {
				if step.Status == "running" {
					row.Active = append(row.Active, step.Node)
				}
			}
			rows = append(rows, row)
		}
	}
	slices.SortStableFunc(rows, func(a, b summary) int { return b.Updated.Compare(a.Updated) })
	respond(w, map[string]any{"repo": localName, "binary": shellQuote(binary()), "repositories": projects, "runs": rows, "warnings": warnings,
		"local_binary": len(projects) == 1 && projects[0].Command == "./hz"})
}

func detail(w http.ResponseWriter, r *http.Request, item run) {
	var ledger []runner.Remark
	var queue asks.Queue
	var warnings []string
	for name, dst := range map[string]any{"ledger.json": &ledger, "asks.json": &queue} {
		if err := readJSON(item.dir, name, dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
			warnings = append(warnings, "Could not read "+name)
		}
	}
	st := item.state
	st.SessionID = ""
	var flow map[string]any
	snapshot := []byte(st.FlowYAML)
	// Старые задачи создавались до записи снимка в state.json.
	if len(snapshot) == 0 {
		switch st.Flow {
		case "":
			snapshot = []byte(flows.Legacy)
		case "fix-and-review", "review", "review-mr", "develop":
			snapshot, _ = hz.FS.ReadFile("graphs/" + st.Flow + ".yaml")
		}
	}
	if len(snapshot) > 0 {
		if err := yaml.Unmarshal(snapshot, &flow); err != nil {
			flow = nil
			warnings = append(warnings, "Could not read task graph")
		}
	}
	var diffs []int
	for i := range st.Steps {
		if st.Steps[i].Mode == "interactive" {
			st.Steps[i].Note = ""
			if st.Steps[i].Status == "ok" && (strings.HasPrefix(st.Steps[i].Summary, "session ") || strings.HasPrefix(st.Steps[i].Summary, "сессия ")) {
				st.Steps[i].Summary = "Session ended"
			}
		}
		if step := st.Steps[i]; validStep(step) && (step.ReviewSHA != "" || strings.HasPrefix(step.Node, "review.")) {
			if info, err := item.dir.Stat(step.Dir + "/in/diff.patch"); err == nil && info.Mode().IsRegular() {
				diffs = append(diffs, i)
			}
		}
	}
	respond(w, map[string]any{"command": item.repo.command(), "label": item.repo.Label, "state": st, "graph": flow, "diffs": diffs, "ledger": ledger, "asks": queue.Asks, "warnings": warnings})
}

var stepDir = regexp.MustCompile(`^nodes/[a-zA-Z0-9._-]+/r[0-9]+-[0-9]+$`)

func validStep(step store.Step) bool {
	return stepDir.MatchString(step.Dir) && filepath.Clean(step.Dir) == step.Dir && strings.HasPrefix(step.Dir, "nodes/"+step.Node+"/")
}

var artifacts = map[string]string{
	"diff": "in/diff.patch", "delta": "in/delta.patch", "result": "output.json",
	"prompt": "prompt.md", "gate": "gate.log", "stderr": "stderr.log",
}

func artifact(w http.ResponseWriter, r *http.Request, item run) {
	index, err := strconv.Atoi(r.PathValue("step"))
	kind := r.PathValue("kind")
	name, ok := artifacts[kind]
	if err != nil || !ok || index < 0 || index >= len(item.state.Steps) || !validStep(item.state.Steps[index]) {
		http.NotFound(w, r)
		return
	}
	path := item.state.Steps[index].Dir + "/" + name
	data, truncated, err := readPart(item.dir, path, 2<<20, kind == "gate" || kind == "stderr")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			w.WriteHeader(http.StatusNoContent)
		} else {
			http.Error(w, "Could not read step file", 500)
		}
		return
	}
	text := string(data)
	if kind == "result" {
		text = contract.Unfence(text)
	}
	respond(w, map[string]any{"text": text, "truncated": truncated})
}

// Ограничиваем чтение больших журналов и диффов, сохраняя конец лога или начало патча.
func readPart(dir *os.Root, path string, limit int64, tail bool) ([]byte, bool, error) {
	info, err := dir.Stat(path)
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, fs.ErrInvalid
	}
	file, err := dir.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	off := int64(0)
	if tail && info.Size() > limit {
		off = info.Size() - limit
	}
	data, err := io.ReadAll(io.NewSectionReader(file, off, limit))
	return data, info.Size() > limit, err
}

type entry struct {
	events.Event
	Step int `json:"step"`
}

func journal(w http.ResponseWriter, r *http.Request, item run) {
	const maxEvents = 250
	failuresOnly := r.URL.Query().Get("errors") == "1"
	selected := -1
	if r.URL.Query().Has("step") {
		n, err := strconv.Atoi(r.URL.Query().Get("step"))
		if err != nil || n < 0 || n >= len(item.state.Steps) {
			http.NotFound(w, r)
			return
		}
		selected = n
	}
	entries := []entry{}
	truncated := false
	skipped := 0
	remaining := int64(4 << 20)
	for i := len(item.state.Steps) - 1; i >= 0; i-- {
		step := item.state.Steps[i]
		if selected >= 0 && selected != i {
			continue
		}
		if !validStep(step) {
			skipped++
			continue
		}
		if remaining <= 0 {
			truncated = true
			break
		}
		// Последовательные номера повторяются при новой попытке. Сохраняем порядок строк.
		data, cut, err := readPart(item.dir, step.Dir+"/events.jsonl", min(remaining, 1<<20), true)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			skipped++
			continue
		}
		remaining -= int64(len(data))
		if cut {
			_, data, _ = bytes.Cut(data, []byte("\n"))
			truncated = true
		}
		for len(data) > 0 {
			line, rest, complete := bytes.Cut(data, []byte("\n"))
			if !complete {
				break
			}
			data = rest
			var e events.Event
			if err := json.Unmarshal(line, &e); err != nil {
				skipped++
				continue
			}
			// Отбираем сбои до ограничения в 250 событий. Границы шагов и их
			// результаты клиент берёт из state, включая шаги без events.jsonl.
			if failuresOnly && e.Kind != "error" && e.Status != "error" && !(e.Kind == "done" && !e.OK) {
				continue
			}
			e.Argv, e.SessionID = nil, ""
			e.Node, e.Round = step.Node, step.Round
			entries = append(entries, entry{e, i})
		}
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return a.Ts.Compare(b.Ts) })
	if len(entries) > maxEvents {
		entries = entries[len(entries)-maxEvents:]
		truncated = true
	}
	respond(w, map[string]any{"events": entries, "truncated": truncated, "skipped": skipped})
}

type version struct{ board, detail, feed uint64 }

// Список меняется при атомарной замене state.json, лента растёт между сменами статуса.
func (s server) version(name, id string) version {
	board, details, feed := fnv.New64a(), fnv.New64a(), fnv.New64a()
	for _, repo := range s.repos() {
		if repo.Root == nil {
			continue
		}
		fmt.Fprintln(board, repo.Name)
		ids, err := repo.ids()
		if err != nil {
			fmt.Fprint(board, err)
		}
		for _, key := range ids {
			if st, err := repo.Root.Stat("runs/" + key + "/state.json"); err == nil {
				fmt.Fprintln(board, key, st.ModTime().UnixNano(), st.Size())
			} else {
				fmt.Fprintln(board, key, err)
			}
		}
	}
	if repo := s.lookup(name); id != "" && repo != nil {
		if item, err := repo.open(id); err == nil {
			defer item.dir.Close()
			for _, name := range []string{"state.json", "asks.json", "ledger.json"} {
				if st, err := item.dir.Stat(name); err == nil {
					fmt.Fprintln(details, name, st.ModTime().UnixNano(), st.Size())
				}
			}
			for _, step := range item.state.Steps {
				if !validStep(step) || step.Status != "running" {
					continue
				}
				for _, name := range []string{"events.jsonl", "gate.log", "stderr.log", "prompt.md", "in/diff.patch", "in/delta.patch", "output.json"} {
					if st, err := item.dir.Stat(step.Dir + "/" + name); err == nil {
						if name == "in/diff.patch" {
							fmt.Fprintln(details, step.Dir)
						}
						fmt.Fprintln(feed, step.Dir, name, st.ModTime().UnixNano(), st.Size())
					}
				}
			}
		}
	}
	return version{board.Sum64(), details.Sum64(), feed.Sum64()}
}
