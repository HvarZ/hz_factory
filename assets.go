// Package hz несёт встроенные ресурсы: граф по умолчанию, промпты, схемы и скиллы.
package hz

import "embed"

//go:embed graphs prompts schemas skills
var FS embed.FS

// WebStyle содержит только стили и шрифты. Демонстрационные данные в hz не попадают.
//
//go:embed mockup/static/app.css mockup/static/workspace.css mockup/static/fonts
var WebStyle embed.FS
