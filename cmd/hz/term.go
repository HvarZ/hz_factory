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
	line := color(glyph) + " " + s.Summary
	if d := s.Ended.Sub(s.Started); d > 3*time.Second {
		line += t.dim(" · " + human(d))
	}
	t.print("%-15s %s", s.Node, line)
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
			fmt.Printf("  %s  Open worktree\n", t.cyan("0"))
		}
		if a.Kind != "handoff" {
			fmt.Printf("  %s\n", t.dim("type instructions for the writer"))
		}
		fmt.Print(t.yellow("  > "))

		line, err := readLine()
		if line == "" && err != nil {
			return "", errors.New("stdin closed. Cannot read a reply")
		}
		line = strings.TrimSpace(line)
		if n, err := strconv.Atoi(line); err == nil {
			switch {
			case n == 0 && a.Worktree != "":
				t.print("%s", t.dim("cd "+a.Worktree+"   # inspect the worktree, then return and enter a number"))
			case n >= 1 && n <= len(a.Options):
				return a.Options[n-1], nil
			default:
				t.print("%s", t.dim("invalid choice"))
			}
			continue
		}
		if line == "" {
			t.print("%s", t.dim("enter a number or text"))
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
	t.print("%s", t.dim("Three optional questions define the checks for this task. Leave a line blank to skip."))
	return store.Packet{
		Criteria: t.lines("What are the acceptance criteria? Enter one per line"),
		Proofs:   t.lines("How can we verify each criterion? Enter cmd: <command> or test: <test command>"),
		Scope:    strings.Fields(strings.ReplaceAll(t.line("Which files can change? Separate paths with commas or leave blank for any file"), ",", " ")),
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

// readLine читает строку с терминала по байту: буферизация не должна съесть ввод TUI writer.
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
		return fmt.Sprintf("%d s", int(d.Seconds()))
	}
	return fmt.Sprintf("%d min %d s", int(d.Minutes()), int(d.Seconds())%60)
}
