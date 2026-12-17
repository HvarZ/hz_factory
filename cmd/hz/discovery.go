package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"hz/internal/web"
)

func projectKey(root string) string {
	key := sha256.Sum256([]byte(root))
	return fmt.Sprintf("%x", key[:8])
}

// Отдельный файл на проект позволяет нескольким процессам hz регистрироваться
// одновременно. Сервер видит запись только после атомарного переименования.
func rememberProject(root string) error {
	dir := filepath.Join(stateHome(), "repositories")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".register-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(root)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, projectKey(root)))
}

func registerProject(root string) {
	if err := rememberProject(root); err != nil {
		fmt.Fprintln(os.Stderr, "Не удалось добавить проект на общую доску:", err)
	}
}

// Пока сервер работает, открытые корни остаются действительны для запросов
// и SSE. Новые снимки не меняют уже выданные срезы.
type discovery struct {
	mu       sync.Mutex
	checked  time.Time
	projects []web.Repository
}

func (d *discovery) snapshot() []web.Repository {
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Since(d.checked) < time.Second {
		return d.projects
	}
	d.checked = time.Now()
	dir := filepath.Join(stateHome(), "repositories")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintln(os.Stderr, "Не удалось прочитать список проектов:", err)
		}
		return d.projects
	}
	known := make(map[string]bool)
	for _, p := range d.projects {
		known[p.Name] = true
	}
	for _, e := range entries {
		key := e.Name()
		if len(key) != 16 || known[key] || !e.Type().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, key))
		path := string(data)
		if err != nil || !filepath.IsAbs(path) || projectKey(path) != key {
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || real != path {
			continue
		}
		root, err := os.OpenRoot(path)
		if err != nil {
			continue
		}
		if st, err := root.Lstat(".git"); err != nil || !(st.IsDir() || st.Mode().IsRegular()) {
			root.Close()
			continue
		}
		d.projects = append(d.projects, web.Repository{Name: key, Label: filepath.Base(path), Root: root})
	}
	return d.projects
}

func (d *discovery) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	closeRepos(d.projects)
}
