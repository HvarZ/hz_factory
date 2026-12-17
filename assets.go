// Package hz несёт встроенные ресурсы: граф по умолчанию, промпты, схемы и скиллы.
package hz

import "embed"

//go:embed graphs prompts schemas skills
var FS embed.FS
