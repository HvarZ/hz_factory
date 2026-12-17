package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	hz "hz"
	"hz/internal/flows"
	"hz/internal/git"
)

func skillPath() (string, error) {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(user, ".codex")
	}
	return filepath.Join(home, "skills", "hz", "SKILL.md"), nil
}

func createFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return writeAndClose(f, data)
}

func writeAndClose(f *os.File, data []byte) error {
	_, err := f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func installSkill(update bool) error {
	path, err := skillPath()
	if err != nil {
		return err
	}
	data, err := hz.FS.ReadFile("skills/hz/SKILL.md")
	if err != nil {
		return err
	}
	err = createFile(path, data)
	if errors.Is(err, os.ErrExist) {
		old, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Equal(old, data) {
			fmt.Println("Навык hz уже установлен")
			return nil
		}
		if !update {
			fmt.Println("Сохранил существующий навык. Для обновления с резервной копией выполни hz init --skill-only --update-skill")
			return nil
		}
		backup, err := os.CreateTemp(filepath.Dir(path), "SKILL.md.backup-*")
		if err != nil {
			return err
		}
		if err := writeAndClose(backup, old); err != nil {
			return err
		}
		fmt.Println("Резервная копия", backup.Name())
		temp, err := os.CreateTemp(filepath.Dir(path), ".skill-*")
		if err != nil {
			return err
		}
		defer os.Remove(temp.Name())
		if err := writeAndClose(temp, data); err != nil {
			return err
		}
		if err = os.Rename(temp.Name(), path); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	fmt.Println("Установлен навык", path)
	fmt.Println("Открой новую сессию Codex, чтобы появился $hz.")
	return nil
}

func initCmd(args []string) error {
	f := flag.NewFlagSet("hz init", flag.ContinueOnError)
	base := f.String("base", "", "базовая ветка без origin/")
	gate := f.String("gate", "", "команда проверки проекта")
	skip := f.Bool("no-skill", false, "настроить только проект")
	only := f.Bool("skill-only", false, "установить только навык Codex")
	update := f.Bool("update-skill", false, "заменить навык Codex с резервной копией")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 || *only && (*base != "" || *gate != "") || *skip && (*only || *update) {
		return errors.New("hz init [--base ветка] [--gate команда] [--no-skill | --skill-only] [--update-skill]")
	}
	if !*only {
		root, err := git.Root(".")
		if err != nil {
			return err
		}
		path := filepath.Join(root, "hz.yaml")
		_, err = os.Lstat(path)
		switch {
		case err == nil:
			if _, err := openEnv(); err != nil {
				return err
			}
			fmt.Println("Сохранил существующий hz.yaml. Чтобы изменить base или gate, отредактируй файл.")
		case errors.Is(err, os.ErrNotExist):
			if *base == "" {
				*base, err = git.DefaultBase(root)
				if err != nil {
					return err
				}
			}
			if err := git.CheckBase(root, *base); err != nil {
				return err
			}
			data, err := yaml.Marshal(project{Base: *base, Gate: *gate})
			if err != nil {
				return err
			}
			if err := createFile(path, data); err != nil {
				return err
			}
			fmt.Println("Создан", path, "· база", *base)
			if *gate == "" {
				fmt.Println("Проверки проекта не заданы. При необходимости добавь gate в hz.yaml.")
			}
		default:
			return err
		}
		if err := git.EnsureRunsIgnored(root, true); err != nil {
			return err
		}
		fmt.Println("Git игнорирует /runs/")
	}
	if !*skip {
		return installSkill(*update)
	}
	return nil
}

func doctorCmd(args []string) error {
	f := flag.NewFlagSet("hz doctor", flag.ContinueOnError)
	name := f.String("flow", "fix-and-review", "сценарий для проверки")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("hz doctor [--flow имя]")
	}
	failed := false
	check := func(label string, err error) {
		if err != nil {
			failed = true
			fmt.Printf("✕ %s — %v\n", label, err)
		} else {
			fmt.Println("✓", label)
		}
	}
	fmt.Println("hz", version, "·", *name)
	_, err := exec.LookPath("git")
	check("Git", err)
	if err == nil {
		e, err := openEnv()
		check("Проект и hz.yaml", err)
		if err == nil {
			root := e.root
			check("Локальные файлы задач", git.EnsureRunsIgnored(root, false))
			check("Коммит HEAD", exec.Command("git", "-C", root, "rev-parse", "--verify", "HEAD").Run())
			check("Автор коммитов Git", exec.Command("git", "-C", root, "var", "GIT_AUTHOR_IDENT").Run())
			ref := git.StartPoint(root, e.p.Base)
			err := git.CheckBase(root, e.p.Base)
			if err == nil {
				if _, err = git.Resolve(root, ref); err != nil {
					err = errors.New("проверь base в hz.yaml и обнови локальные ссылки Git")
				}
			}
			check("База "+ref, err)
			if strings.TrimSpace(e.p.Gate) == "" {
				fmt.Println("· gate не задан, проверки проекта пропускаются")
			}
		}
	}
	path, err := skillPath()
	if err == nil {
		skill, readErr := os.ReadFile(path)
		want, _ := hz.FS.ReadFile("skills/hz/SKILL.md")
		if readErr != nil {
			err = fmt.Errorf("%w. Выполни hz init --skill-only", readErr)
		} else if !bytes.Equal(skill, want) {
			fmt.Println("· Установленный навык отличается от встроенного")
		}
	}
	check("Навык Codex", err)
	doc, err := flows.Read(*name)
	check("Сценарий "+*name, err)
	if err == nil {
		g, err := flows.Parse([]byte(doc.YAML))
		if err != nil {
			return err
		}
		bins := []string{"codex"}
		for _, n := range g.Nodes {
			if n.Kind == "harness" && !slices.Contains(bins, n.Harness) {
				bins = append(bins, n.Harness)
			}
		}
		for _, bin := range bins {
			env := "HZ_" + strings.ToUpper(bin)
			path := os.Getenv(env)
			if path == "" {
				path = bin
			}
			if _, err := exec.LookPath(path); err != nil {
				check(bin, fmt.Errorf("проверь PATH или %s", env))
			} else {
				check(bin, nil)
			}
		}
	}
	if failed {
		return errors.New("исправь ошибки и повтори hz doctor")
	}
	fmt.Println("Локальные проверки прошли. Доступ к моделям и GitLab не проверялся.")
	return nil
}
