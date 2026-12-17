// Package runner обходит граф: круги, реестр замечаний, триаж. Правила — docs/02, логика триажа — docs/03.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"time"

	"hz/internal/asks"
	"hz/internal/events"
	"hz/internal/git"
	"hz/internal/graph"
	"hz/internal/harness"
	"hz/internal/store"
)

// AskFunc печатает вопрос человеку и возвращает ответ: вариант или свой текст.
type AskFunc func(asks.Ask) (string, error)

type Deps struct {
	Harness map[string]harness.Runner
	Assets  fs.FS
	Gate    string // команда гейта из hz.yaml
	Ask     AskFunc
	Live    func(events.Event) // живая лента событий шага
	Step    func(store.Step)   // шаг завершён
	Out     func(format string, a ...any)
}

type activation struct {
	node string
	edge *graph.Edge
}

type Runner struct {
	run         *store.Run
	g           *graph.Graph
	d           Deps
	led         ledger
	asks        *asks.Queue
	force       map[string]bool // узлы, которые нужно запустить вне рёбер
	interactive map[string]bool // из них — в терминале человека
	redecide    bool            // триаж пересматривает решение по тому же реестру
}

func New(run *store.Run, g *graph.Graph, d Deps) (*Runner, error) {
	r := &Runner{run: run, g: g, d: d, force: map[string]bool{}, interactive: map[string]bool{}}
	if err := store.ReadJSON(run.Path("ledger.json"), &r.led); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	q, err := asks.Load(run.Path("asks.json"))
	if err != nil {
		return nil, err
	}
	r.asks = q
	for _, n := range g.Nodes {
		if n.Kind == "triage" && n.MaxRounds > 0 && (run.State.MaxRounds == 0 || len(run.State.Steps) == 0) {
			run.State.MaxRounds = n.MaxRounds
		}
	}
	return r, nil
}

func (r *Runner) st() *store.State { return &r.run.State }

func (r *Runner) saveLedger() error { return store.WriteJSON(r.run.Path("ledger.json"), r.led) }

func (r *Runner) out(format string, a ...any) {
	if r.d.Out != nil {
		r.d.Out(format, a...)
	}
}

// Cycle обходит граф, пока есть готовые узлы. handoff — сдача на ревью: коммит и запуск с точки входа.
func (r *Runner) Cycle(ctx context.Context, handoff bool) error {
	st := r.st()
	if st.Status == "cancelled" || st.Status == "done" {
		return nil
	}
	if st.BaseSHA == "" {
		r.out("⚠ В старой задаче нет SHA базы. Для сравнения используется ветка %s.", st.Base)
	}
	if st.PendingWriter != "" || st.Publication != nil {
		return nil
	}
	if len(st.Steps) == 0 && !handoff && st.Status == "review" {
		r.force[r.g.Entries["review"]] = true
	}
	if handoff {
		if _, _, err := git.CommitAll(st.Worktree, "hz: writer, круг "+strconv.Itoa(st.Round)); err != nil {
			return err
		}
		full, err := git.Diff(st.Worktree, st.DiffBase())
		if err != nil {
			return err
		}
		if len(full) == 0 {
			r.out("нечего сдавать: ветка %s не отличается от %s", st.Branch, st.Base)
			return nil
		}
		if entry := r.g.Entries["review"]; entry != "" {
			r.force[entry] = true
		} else {
			return errors.New("в графе нет точки входа review")
		}
		st.Status = "writing"
		if err := r.run.Save(); err != nil {
			return err
		}
	}
	for {
		if st.Publication != nil || st.Status == "done" {
			break
		}
		stop, err := r.settle()
		if err != nil || stop {
			return err
		}
		ready := r.ready()
		if len(ready) == 0 {
			if r.stuck() {
				continue
			}
			break
		}
		if len(ready) > 1 {
			for _, a := range ready {
				n := r.g.Nodes[a.node]
				if n.Kind != "harness" || isWriter(n) {
					return errors.New("параллельные ветки поддерживаются только для reviewer")
				}
			}
		}
		if a := ready[0]; st.External && isWriter(r.g.Nodes[a.node]) {
			if a.edge != nil && a.edge.Guard.Max > 0 {
				st.Guards[a.edge.Key()]++
			}
			st.PendingWriter, st.Status, st.Reason = a.node, "waiting", "Замечания переданы текущей сессии writer"
			return r.run.Save()
		}
		if err := r.runAll(ctx, ready); err != nil {
			return err
		}
	}
	if st.Status == "review" {
		st.Status, st.Reason = "waiting", "обход остановился: нет готовых шагов"
		r.out("⚠ цикл остановился: нет готовых шагов")
	}
	return r.run.Save()
}

// StartWriter запускает writer в терминале человека — первый шаг команды hz new.
func (r *Runner) StartWriter(ctx context.Context) error {
	name := r.g.Entries["write"]
	if name == "" || r.g.Nodes[name] == nil {
		return errors.New("в графе нет точки входа write")
	}
	r.interactive[name] = true
	return r.runAll(ctx, []activation{{node: name}})
}

// settle задаёт открытые вопросы и говорит, должен ли цикл остановиться.
func (r *Runner) settle() (bool, error) {
	for _, a := range r.asks.Open() {
		if r.d.Ask == nil {
			return true, fmt.Errorf("вопрос %d открыт, а спросить некому", a.ID)
		}
		ans, err := r.d.Ask(a)
		if err != nil {
			return true, fmt.Errorf("вопрос %d остаётся открытым: %w", a.ID, err)
		}
		if a.Kind == "exhausted" && a.Action(ans) == "finish" {
			return true, r.Finish()
		}
		stop, err := r.apply(a, ans)
		if err != nil {
			return true, err
		}
		r.asks.Answer(a.ID, ans)
		if err := errors.Join(r.asks.Save(), r.saveLedger(), r.run.Save()); err != nil {
			return true, err
		}
		if stop { // сдача отложена, задачу взял человек или отмена
			return true, nil
		}
	}
	return false, nil
}

// apply проводит ответ человека в состояние задачи и говорит, остановить ли цикл.
func (r *Runner) apply(a asks.Ask, ans string) (bool, error) {
	st := r.st()
	action := a.Action(ans)
	if action == "cancel" {
		st.Status, st.Reason, st.Outcome = "cancelled", "отменил человек", ""
		return true, nil
	}
	free := action == "" && ans != ""
	stop := false
	switch a.Kind {
	case "handoff":
		if action == "" {
			return true, fmt.Errorf("нужен номер варианта")
		}
		switch action {
		case "review":
			st.Status = "review"
		case "override":
			for i := range st.Steps { // красный гейт пропускаем только по слову человека
				if s := &st.Steps[i]; s.Dir == a.Ref && s.Status == "fail" {
					s.Result, s.Note = "pass", "человек: всё равно на ревью"
				}
			}
			st.Status = "review"
		case "edit":
			r.forceWriter(true)
		case "postpone":
			stop = true
		}
	case "dispute":
		m := r.led.get(a.Ref)
		if m == nil {
			break
		}
		switch action {
		case "accept_writer":
			m.State = "accepted"
			m.hist(st.Round, "человек принял позицию writer")
		case "accept_reviewer":
			m.State = "open"
			m.hist(st.Round, "человек потребовал исправить")
			st.Answer = fmt.Sprintf("Человек решил: замечание %s нужно исправить.", m.ID)
		default: // ещё круг с обоими аргументами или свой текст
			m.State, m.Streak = "open", 0
			m.hist(st.Round, "человек: ещё круг с обоими аргументами")
			st.Answer = fmt.Sprintf("Человек просит ещё круг по замечанию %s, выложи оба довода.\nДовод writer: %s\nДовод reviewer: %s", m.ID, m.Writer, m.Reviewer)
			if free {
				st.Answer += "\nСлова человека: " + ans
			}
		}
		r.redecide = true
		r.force[r.triageNode()] = true
		st.Status = "review"
	case "exhausted":
		switch action {
		case "take":
			stop = true
			st.Status, st.Reason = "taken", "взял на себя"
		default: // ещё круги или свой текст
			st.MaxRounds += 2
			r.redecide = true
			r.force[r.triageNode()] = true
			st.Status = "review"
			if free {
				st.Answer = ans
			}
		}
	case "failed", "guard":
		if a.Kind == "guard" {
			st.Guards[a.Ref] = 0
		} else {
			r.force[a.Ref] = true
		}
		st.Status = "review"
		if free {
			st.Answer = ans
		}
	case "writer":
		st.Answer = ans
		r.forceWriter(false)
		st.Status = "review"
	}
	return stop, nil
}

func (r *Runner) forceWriter(interactive bool) {
	for name, n := range r.g.Nodes {
		if isWriter(n) {
			r.force[name] = true
			r.interactive[name] = interactive
		}
	}
}

func (r *Runner) triageNode() string {
	for _, name := range sortedKeys(r.g.Nodes) {
		if r.g.Nodes[name].Kind == "triage" {
			return name
		}
	}
	return ""
}

// reviewers — узлы с ребром в триаж.
func (r *Runner) reviewers() []string {
	t := r.triageNode()
	var out []string
	for _, e := range r.g.Into(t) {
		out = append(out, e.From)
	}
	sort.Strings(out)
	return out
}

func isWriter(n *graph.Node) bool { return n.Session == "persistent" }

func (r *Runner) guardOpen(e *graph.Edge) bool {
	return e.Guard.Max <= 0 || r.st().Guards[e.Key()] < e.Guard.Max
}

// ready находит узлы, которые пора запустить, по правилам готовности из docs/02.
func (r *Runner) ready() []activation {
	st := r.st()
	latest := map[string]store.Step{}
	for _, s := range st.Steps {
		if old, ok := latest[s.Node]; !ok || !s.Started.Before(old.Started) {
			latest[s.Node] = s
		}
	}
	// закончился ли источник после последнего запуска приёмника
	finished := func(node string, since time.Time) (store.Step, bool) {
		s, ok := latest[node]
		return s, ok && s.Finished() && s.Ended.After(since)
	}
	var out []activation
	seen := map[string]bool{}
	add := func(node string, e *graph.Edge) {
		if node != "" && !seen[node] {
			seen[node] = true
			out = append(out, activation{node, e})
		}
	}
	// Прерванный запуск и принудительный идут вне рёбер.
	for _, node := range sortedKeys(latest) {
		if latest[node].Ended.IsZero() {
			add(node, nil)
		}
	}
	for _, node := range sortedKeys(r.force) {
		delete(r.force, node)
		add(node, nil)
	}
	writing := st.Status == "writing" // до слов «на ревью» идёт только сдача: гейт и вопрос
	for _, name := range sortedKeys(r.g.Nodes) {
		if seen[name] || (writing && name != r.g.Entries["review"]) {
			continue
		}
		var fired, plain *graph.Edge // условное ребро сработало; рёбра без условия готовы все
		plainN, plainOK := 0, true
		for _, e := range r.g.Into(name) {
			if e.From == "start" {
				continue // точку входа запускает команда
			}
			if seen[e.From] {
				plainOK = false // источник вот-вот запустится снова: ребро из него ждёт
				continue
			}
			s, ok := finished(e.From, latest[name].Started)
			if e.When != "" {
				if ok && s.Result == e.When { // условное ребро срабатывает и на неудачу: fail, error
					fired = e
				}
				continue
			}
			if plain == nil {
				plain = e
			}
			plainN++
			if !ok || !s.Done() { // ребро без условия идёт только по успеху источника
				plainOK = false
			}
		}
		switch {
		case fired != nil && r.guardOpen(fired):
			add(name, fired)
		case plainN > 0 && plainOK && r.guardOpen(plain): // fan-in: все источники успешно завершились с прошлого запуска
			add(name, plain)
		}
	}
	return out
}

// runAll запускает узлы параллельно. Состояние задачи меняет только этот поток: горутины возвращают готовый шаг.
func (r *Runner) runAll(ctx context.Context, ready []activation) error {
	st := r.st()
	// Повтор оборванной проверки должен читать тот же коммит, что и второй reviewer.
	var reviewSHA string
	for i := len(st.Steps) - 1; i >= 0; i-- {
		prev := st.Steps[i]
		if prev.Round != st.Round || r.g.Nodes[prev.Node] == nil || r.g.Nodes[prev.Node].Kind == "gate" || isWriter(r.g.Nodes[prev.Node]) {
			break
		}
		if prev.ReviewSHA != "" {
			reviewSHA = prev.ReviewSHA
			break
		}
	}
	idx := map[string]int{}
	for _, a := range ready {
		prev, had := r.run.Last(a.node)
		mode := "headless"
		if r.interactive[a.node] || (had && prev.Ended.IsZero() && prev.Mode == "interactive") {
			mode = "interactive"
		}
		delete(r.interactive, a.node)
		step := store.Step{Dir: fmt.Sprintf("nodes/%s/r%d-%d", a.node, st.Round, r.run.Count(a.node, st.Round)+1),
			Node: a.node, Round: st.Round, Mode: mode, Started: time.Now(), Status: "running"}
		if n := r.g.Nodes[a.node]; n.Kind == "harness" && !isWriter(n) {
			if reviewSHA == "" {
				head, err := git.HEAD(st.Worktree)
				if err != nil {
					return err
				}
				reviewSHA = head
			}
			step.ReviewSHA = reviewSHA
		}
		st.Steps = append(st.Steps, step)
		idx[a.node] = len(st.Steps) - 1
		if a.edge != nil && a.edge.Guard.Max > 0 {
			st.Guards[a.edge.Key()]++
		}
	}
	for i := range st.Steps { // прежние незавершённые записи этих узлов считаются прерванными
		if s := &st.Steps[i]; s.Status == "running" && idx[s.Node] != i {
			s.Status, s.Result, s.Summary, s.Ended = "error", "error", "прерван: терминал закрыт", time.Now()
		}
	}
	if err := r.run.Save(); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type done struct {
		i    int
		step store.Step
		err  error
	}
	ch := make(chan done, len(ready))
	for _, a := range ready {
		i := idx[a.node]
		worker := r
		if len(ready) > 1 && st.Steps[i].ReviewSHA != "" {
			// Чтение истории шагов не должно пересекаться с записью результата соседней проверки.
			snapshot := *r
			snapshot.run = &store.Run{Root: r.run.Root, Dir: r.run.Dir, State: *st}
			snapshot.run.State.Steps = append([]store.Step(nil), st.Steps...)
			worker = &snapshot
		}
		go func() {
			step, err := worker.execute(ctx, a, worker.st().Steps[i])
			ch <- done{i, step, err}
		}()
	}
	var first error
	for range ready {
		d := <-ch
		if d.err != nil {
			cancel()
			if first == nil {
				first = d.err
			}
			continue
		}
		st.Steps[d.i] = d.step
		err := r.after(d.step)
		if err == nil {
			err = r.run.Save()
		}
		if err != nil {
			cancel()
			if first == nil {
				first = err
			}
		}
	}
	return first
}

// execute запускает один узел и возвращает заполненный шаг.
func (r *Runner) execute(ctx context.Context, a activation, step store.Step) (store.Step, error) {
	n := r.g.Nodes[a.node]
	dir := r.run.Path(step.Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return step, err
	}
	switch {
	case n.Kind == "gate" || n.Kind == "command":
		ctx, cancel := context.WithTimeout(ctx, r.timeout(n, 10*time.Minute))
		defer cancel()
		result, err := r.shell(ctx, n, &step)
		if err != nil {
			return step, err
		}
		step.Status = result
		step.Result = step.Status
	case n.Kind == "source":
		step.Status, step.Result, step.Summary = "ok", "ok", "Версия для ревью зафиксирована"
		if r.st().CodexComments && r.g.Entries["review"] == a.node {
			step.Summary = "Исходная сессия Codex передала версию MR на ревью"
		}
	case n.Kind == "action":
		if err := r.preparePublication(&step, n.Uses); err != nil {
			return step, err
		}
		step.Status, step.Result = "ok", "ok"
		if p := r.st().Publication; p != nil {
			if err := store.WriteJSON(r.run.Path(step.Dir, "output.json"), p); err != nil {
				return step, err
			}
		}
	case n.Kind == "triage":
		decision, err := r.triage(&step)
		if err != nil {
			return step, err
		}
		step.Status = decision
		step.Result = step.Status
		if n.Comments && decision == "done" {
			if err := r.preparePublication(&step, "gitlab.comments"); err != nil {
				return step, err
			}
		}
	case step.Mode == "interactive":
		if err := r.writerInteractive(n, &step); err != nil {
			return step, err
		}
	default:
		if err := r.headless(ctx, n, &step); err != nil {
			return step, err
		}
	}
	step.Ended = time.Now()
	return step, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
