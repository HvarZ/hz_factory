# Autonomous writer turn

Cycle {{.round}}, attempt {{.attempt}}. Worktree `{{.worktree}}`, branch `{{.branch}}`.

## Files

{{range $k, $v := .files}}- `{{$k}}` — `{{$v}}`
{{end}}
## Instructions

1. Read the task, the review verdicts and the blocking findings.
2. Fix each blocking finding or explain why you declined it. If `gate_log` is available, address the failed checks first.
3. If `answer` is available, prioritize the user’s decision or instructions.
4. Run appropriate checks to confirm the build and tests pass.
5. Return JSON matching the schema. Include resolved finding IDs in `fixes`, declined IDs with reasons in `declined` and your own decisions in `assumptions`.

## Schema

```json
{{.schema}}
```
