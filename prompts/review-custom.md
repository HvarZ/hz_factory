# Worker assignment

Cycle {{.round}}. Task “{{.task}}”. Your current directory contains a separate worktree at the commit under review on branch `{{.branch}}`.

Read the task files.
{{range $k, $v := .files}}- `{{$k}}` — `{{$v}}`
{{end}}
Access only the listed files inside `runs/` and `.git`. Stay within the current repository. Do not use personal settings or skills.

Return only JSON matching this schema.

```json
{{.schema}}
```

## Instructions for this step
