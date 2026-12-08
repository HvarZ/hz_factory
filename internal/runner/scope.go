package runner

import (
	"path/filepath"
	"strings"

	"hz/internal/contract"
)

func has(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}

// OutOfScope возвращает файлы вне границ пакета задачи. Границы не заданы — менять можно всё.
func OutOfScope(files, scope []string) []string {
	var out []string
	for _, f := range files {
		if !inScope(f, scope) {
			out = append(out, f)
		}
	}
	return out
}

func inScope(file string, scope []string) bool {
	if len(scope) == 0 {
		return true
	}
	for _, p := range scope {
		p = strings.TrimSpace(p)
		switch {
		case p == "":
		case strings.HasSuffix(p, "/**") || strings.HasSuffix(p, "/"):
			if dir := strings.TrimRight(p, "*/"); file == dir || strings.HasPrefix(file, dir+"/") {
				return true
			}
		default:
			if ok, _ := filepath.Match(p, file); ok || strings.HasPrefix(file, p+"/") {
				return true
			}
		}
	}
	return false
}

// coversUnasked проверяет, что на каждый файл есть замечание unasked.
func coversUnasked(v contract.Verdict, files []string) bool {
	seen := map[string]bool{}
	for _, i := range v.Issues {
		if i.Kind == "unasked" {
			seen[i.File] = true
		}
	}
	for _, f := range files {
		if !seen[f] {
			return false
		}
	}
	return true
}
