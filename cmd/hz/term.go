package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"hz/internal/asks"
	"hz/internal/events"
	"hz/internal/store"
)

// term — вывод в терминал: строка на шаг, живая лента, вопросы с вариантами.
type term struct {
	color bool
}

func newTerm() *term {
	info, err := os.Stdout.Stat()
	tty := err == nil && info.Mode()&os.ModeCharDevice != 0
	return &term{color: tty && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"}
}

func (t *term) paint(code, s string) string {
	if !t.color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (t *term) dim(s string) string    { return t.paint("2", s) }
func (t *term) red(s string) string    { return t.paint("31", s) }
func (t *term) green(s string) string  { return t.paint("32", s) }
func (t *term) yellow(s string) string { return t.paint("33", s) }
func (t *term) cyan(s string) string   { return t.paint("36", s) }

func (t *term) print(format string, a ...any) {
	fmt.Printf(format+"\n", a...)
}

func (t *term) dimf(format string, a ...any) { t.print("%s", t.dim(fmt.Sprintf(format, a...))) }

func (t *term) step(s store.Step) {
	glyph, color := "●", t.green
	switch s.Status {
	case "fail", "error":
		glyph, color = "✕", t.red
	case "continue":
		glyph, color = "▸", t.cyan
	case "done":
		glyph, color = "✓", t.green
	}
	name := s.Node
	if name == "writer" {
		name = "писарь"
	}
	line := color(glyph) + " " + s.Summary
	if d := s.Ended.Sub(s.Started); d > 3*time.Second {
		line += t.dim(" · " + human(d))
	}
	t.print("%-15s %s", name, line)
}

// live — узкие строки ленты: что шаг делает прямо сейчас.
func (t *term) live(e events.Event) {
	switch e.Kind {
	case "tool":
		glyph := "✓"
		if e.Status == "error" {
			glyph = "✕"
		} else if e.Status != "ok" {
			return
		}
		t.print("     %s %s %s", e.Node, glyph, t.dim(clip(e.Title, 110)))
	case "message":
		if line := firstLine(e.Text); line != "" && !strings.HasPrefix(line, "{") { // JSON ответа не печатаем
			t.print("     %s ▸ %s", e.Node, t.dim(clip(line, 110)))
		}
	}
}

// ask печатает вопрос с вариантами и возвращает ответ: выбранный вариант или свой текст.
func (t *term) ask(a asks.Ask) (string, error) {
	for {
		fmt.Printf("\n%s\n", t.yellow("⚠ "+strings.ReplaceAll(a.Text, "\n", "\n  ")))
		if a.Log != "" {
			t.print("%s", t.dim(tail(a.Log, 12)))
		}
		for i, o := range a.Options {
			fmt.Printf("  %s  %s\n", t.cyan(strconv.Itoa(i+1)), o)
		}
		if a.Worktree != "" {
			fmt.Printf("  %s  Открыть worktree\n", t.cyan("0"))
		}
		if a.Kind != "handoff" {
			fmt.Printf("  %s\n", t.dim("свой текст — указание писарю"))
		}
		fmt.Print(t.yellow("  > "))

		line, err := readLine()
		if line == "" && err != nil {
			return "", errors.New("stdin закрыт — ответить некому")
		}
		line = strings.TrimSpace(line)
		if n, err := strconv.Atoi(line); err == nil {
			switch {
			case n == 0 && a.Worktree != "":
				t.print("%s", t.dim("cd "+a.Worktree+"   # посмотрел — возвращайся и отвечай номером"))
			case n >= 1 && n <= len(a.Options):
				return a.Options[n-1], nil
			default:
				t.print("%s", t.dim("нет такого варианта"))
			}
			continue
		}
		if line == "" {
			t.print("%s", t.dim("нужен номер варианта или текст"))
			continue
		}
		return line, nil
	}
}

func (t *term) line(prompt string) string {
	if !isTerminal() {
		return ""
	}
	t.print("%s", t.dim(prompt))
	s, _ := readLine()
	return strings.TrimSpace(s)
}

// lines читает строки до пустой.
func (t *term) lines(prompt string) []string {
	if !isTerminal() {
		return nil
	}
	t.print("%s", t.dim(prompt))
	var out []string
	for {
		fmt.Print(t.yellow("  > "))
		s, err := readLine()
		s = strings.TrimSpace(s)
		if s == "" {
			if err == nil {
				t.print("%s", t.dim("  >"))
			}
			return out
		}
		out = append(out, s)
	}
}

// packet — три необязательных вопроса о пакете задачи.
func (t *term) packet() store.Packet {
	if !isTerminal() {
		return store.Packet{}
	}
	t.print("%s", t.dim("Три необязательных вопроса: что запишешь здесь, потом охраняется кодом. Пустая строка — пропустить."))
	return store.Packet{
		Criteria: t.lines("Что считать готовым? По критерию на строку"),
		Proofs:   t.lines("Чем доказать? На критерий: cmd: <команда> или test: <команда теста>"),
		Scope:    strings.Fields(strings.ReplaceAll(t.line("Какие файлы менять? Через запятую, пусто — любые"), ",", " ")),
	}
}

func (t *term) report(lines []string) {
	for i, l := range lines {
		if i == 0 {
			t.print("%s", l)
		} else {
			t.print("%s", t.dim(l))
		}
	}
}

// readLine читает строку с терминала по байту: буферизация не должна съесть ввод TUI писаря.
func readLine() (string, error) {
	var b []byte
	buf := make([]byte, 1)
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 && buf[0] == '\n' {
			return string(b), nil
		}
		if n > 0 && buf[0] != '\r' {
			b = append(b, buf[0])
		}
		if err != nil {
			return string(b), err
		}
	}
}

func tail(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	nonEmpty := []string{}
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			nonEmpty = append(nonEmpty, l)
		}
	}
	if len(nonEmpty) > n {
		nonEmpty = nonEmpty[len(nonEmpty)-n:]
	}
	return strings.Join(nonEmpty, "\n")
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func human(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%d с", int(d.Seconds()))
	}
	return fmt.Sprintf("%d мин %d с", int(d.Minutes()), int(d.Seconds())%60)
}
