package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"hz/internal/git"
	"hz/internal/web"
)

var repoName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

func boardConfig(path string) (map[string]string, error) {
	explicit := path != ""
	if !explicit {
		dir := os.Getenv("XDG_CONFIG_HOME")
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			dir = filepath.Join(home, ".config")
		}
		path = filepath.Join(dir, "hz", "config.yaml")
	}
	data, err := os.ReadFile(path)
	if !explicit && errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Repositories map[string]string `yaml:"repositories"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("check %s: %w", path, err)
	}
	if len(cfg.Repositories) == 0 {
		return nil, fmt.Errorf("add at least one project under repositories in %s", path)
	}
	for name, dir := range cfg.Repositories {
		if !repoName.MatchString(name) {
			return nil, fmt.Errorf("invalid repository name %q in %s. Start with a letter or digit, then use letters, digits, dots, underscores or hyphens", name, path)
		}
		if strings.HasPrefix(dir, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			dir = filepath.Join(home, dir[2:])
		}
		if !filepath.IsAbs(dir) {
			return nil, fmt.Errorf("for %s in %s, use an absolute path or a path starting with ~/", name, path)
		}
		cfg.Repositories[name] = dir
	}
	return cfg.Repositories, nil
}

func closeRepos(repos []web.Repository) {
	for _, repo := range repos {
		if repo.Root != nil {
			repo.Root.Close()
		}
	}
}

// При запуске без списка пустое имя сохраняет короткие ссылки /runs/<id>.
func openRepos(paths map[string]string) ([]web.Repository, error) {
	if paths == nil {
		paths = map[string]string{"": "."}
	}
	var repos []web.Repository
	seen := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(paths)) {
		dir := paths[name]
		root, err := git.Root(dir)
		if err == nil && name != "" {
			// Не подключаем родительский проект по ошибке в пути.
			var real string
			real, err = filepath.EvalSymlinks(dir)
			if err == nil && real != root {
				err = fmt.Errorf("specify the root of repository %s", root)
			}
		}
		var handle *os.Root
		if err == nil {
			if other, ok := seen[root]; ok {
				closeRepos(repos)
				return nil, fmt.Errorf("%s and %s point to the same repository %s", other, name, root)
			}
			handle, err = os.OpenRoot(root)
		}
		if err != nil {
			if name == "" {
				return nil, err
			}
			fmt.Fprintf(os.Stderr, "Skipping %s (%s): %v\n", name, dir, err)
		} else {
			seen[root] = name
		}
		repos = append(repos, web.Repository{Name: name, Root: handle})
	}
	if len(seen) == 0 {
		return nil, errors.New("could not open any repositories. Check the paths under repositories")
	}
	return repos, nil
}
