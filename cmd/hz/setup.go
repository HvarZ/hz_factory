package main

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"hz/internal/flows"
	"hz/internal/git"
	"hz/internal/harness"
)

func chooseWriter(id string, interactive bool) (harness.Connector, error) {
	if id != "" {
		return harness.Lookup(id)
	}
	saved, ok, err := flows.DefaultWriter()
	if err != nil || ok {
		return saved, err
	}
	var available []string
	for _, c := range harness.Connectors {
		if _, err := c.Binary(); err == nil && c.Writer {
			available = append(available, c.ID)
		}
	}
	if len(available) == 0 {
		return saved, nil
	}
	selected := available[0]
	if len(available) > 1 && interactive {
		fmt.Printf("Choose your default writer (%s) [%s] ", strings.Join(available, ", "), selected)
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && err != io.EOF {
			return harness.Connector{}, err
		}
		if answer := strings.TrimSpace(line); answer != "" {
			if !slices.Contains(available, answer) {
				return harness.Connector{}, fmt.Errorf("choose an installed writer from %s", strings.Join(available, ", "))
			}
			selected = answer
		}
	}
	return harness.Lookup(selected)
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

func installSkill(c harness.Connector, update bool) error {
	path := c.SkillPath()
	data, err := c.Instructions()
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
			fmt.Println("The hz chat command is already installed")
			return nil
		}
		if !update {
			fmt.Println("Kept the existing command. To back it up and update it, run hz init --skill-only --update-skill --writer " + c.ID)
			return nil
		}
		backup, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".backup-*")
		if err != nil {
			return err
		}
		if err := writeAndClose(backup, old); err != nil {
			return err
		}
		fmt.Println("Backup", backup.Name())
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
	fmt.Println("Installed chat command", path)
	fmt.Printf("Open a new %s session to use %s.\n", c.Name, c.Command)
	return nil
}

func initCmd(args []string) error {
	f := flag.NewFlagSet("hz init", flag.ContinueOnError)
	writer := f.String("writer", "", "default writer for built-in flows (codex, opencode, claude)")
	base := f.String("base", "", "base branch without origin/")
	gate := f.String("gate", "", "project check command")
	skip := f.Bool("no-skill", false, "configure the project only")
	only := f.Bool("skill-only", false, "install the writer command only")
	update := f.Bool("update-skill", false, "back up and replace the writer command")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 || *only && (*base != "" || *gate != "") || *skip && (*only || *update) {
		return errors.New("hz init [--writer name] [--base branch] [--gate command] [--no-skill | --skill-only] [--update-skill]")
	}
	c, err := chooseWriter(*writer, isTerminal() && !*skip)
	if err != nil {
		return err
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
			fmt.Println("Kept the existing hz.yaml. Edit the file to change base or gate.")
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
			fmt.Println("Created", path, "· base", *base)
			if *gate == "" {
				fmt.Println("No project checks configured. Add a gate to hz.yaml to run checks.")
			}
		default:
			return err
		}
		if err := git.EnsureRunsIgnored(root, true); err != nil {
			return err
		}
		fmt.Println("Git ignores /runs/")
	}
	if !*skip {
		if err := installSkill(c, *update); err != nil {
			return err
		}
	}
	if !*only && (!*skip || *writer != "") {
		if err := flows.SetWriter(c); err != nil {
			return err
		}
		fmt.Println("Default writer for built-in flows ·", c.Name)
	}
	return nil
}

func doctorCmd(args []string) error {
	f := flag.NewFlagSet("hz doctor", flag.ContinueOnError)
	name := f.String("flow", "fix-and-review", "flow to check")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("hz doctor [--flow name]")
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
		check("Project and hz.yaml", err)
		if err == nil {
			root := e.root
			check("Local task files", git.EnsureRunsIgnored(root, false))
			check("HEAD commit", exec.Command("git", "-C", root, "rev-parse", "--verify", "HEAD").Run())
			check("Git author", exec.Command("git", "-C", root, "var", "GIT_AUTHOR_IDENT").Run())
			ref := git.StartPoint(root, e.p.Base)
			err := git.CheckBase(root, e.p.Base)
			if err == nil {
				if _, err = git.Resolve(root, ref); err != nil {
					err = errors.New("check base in hz.yaml and update your local Git refs")
				}
			}
			check("Base "+ref, err)
			if strings.TrimSpace(e.p.Gate) == "" {
				fmt.Println("· No gate configured. Skipping project checks.")
			}
		}
	}
	doc, err := flows.Read(*name)
	check("Flow "+*name, err)
	if err == nil {
		g, err := flows.Parse([]byte(doc.YAML))
		if err != nil {
			return err
		}
		writer := flows.Writer(g)
		path := writer.SkillPath()
		skill, skillErr := os.ReadFile(path)
		if skillErr != nil {
			skillErr = fmt.Errorf("%w. Run hz init --skill-only --writer %s", skillErr, writer.ID)
		} else if want, err := writer.Instructions(); err != nil {
			return err
		} else if !bytes.Equal(skill, want) {
			fmt.Printf("· Local command differs. To back up and update, run hz init --skill-only --writer %s --update-skill\n", writer.ID)
		}
		check(writer.Name+" "+writer.Command, skillErr)
		bins := []string{writer.ID}
		for _, n := range g.Nodes {
			if n.Kind == "harness" && !slices.Contains(bins, n.Harness) {
				bins = append(bins, n.Harness)
			}
		}
		for _, bin := range bins {
			c, err := harness.Lookup(bin)
			if err == nil {
				_, err = c.Binary()
			}
			check(bin, err)
		}

	}
	if failed {
		return errors.New("fix the errors and run hz doctor again")
	}
	fmt.Println("Local checks passed. Model and GitLab access were not tested.")
	return nil
}
