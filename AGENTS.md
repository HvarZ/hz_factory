# hz

hz coordinates local code reviews across Codex, OpenCode and Claude Code. The developer
works with a writer in an existing chat, then hands a snapshot to independent workers.
The runner checks the project, collects findings and returns requested fixes
to the writer. The local dashboard shows progress and edits flow definitions.

## Repository map

- `cmd/hz/` contains the CLI, project setup, repository discovery and terminal UI.
- `internal/flows/` resolves built-in and user flows. `internal/graph/` loads
  presets and validates the graph.
- `internal/runner/` runs steps and review cycles, tracks findings and handles triage.
- `internal/harness/` registers CLI connectors and their capabilities. `internal/events/` normalizes their logs.
- `internal/contract/` validates agent responses against JSON schemas.
- `internal/store/` owns task state in `runs/<id>/`. `internal/asks/` manages
  questions. `internal/git/` and `internal/gitlab/` handle repositories and MRs.
- `internal/web/` serves the loopback dashboard and the assets in `ui/`.
- `graphs/`, `prompts/`, `schemas/` and `skills/` are embedded in the binary.
  Edit the source files and rebuild to test changes.
- See [flows](docs/11-flows.md), [graph format](docs/02-graph-format.md) and
  [agent contracts](docs/03-contract.md).

## Working agreements

- Prefer the Go standard library. The two direct dependencies are YAML and JSON Schema validation.
- Use fake harnesses in tests. Never call a model or publish to a real GitLab project from tests.
- Write the web UI, CLI, onboarding guide, root README.md and AGENTS.md in English.
  Keep the Russian reference documentation in Russian.
- Leave `DESIGN.md` untouched. Keep `runs/`, local credentials and personal
  configurations out of Git. Use temporary repositories and homes in tests.
- Preserve saved flow snapshots for existing tasks and explicit confirmation
  before publishing to GitLab.
- Keep the chat writer independent from the worker CLI. Only Codex supports
  managed terminal sessions with `hz new` and `hz attach`. Exercise each
  connector with a temporary profile and fake CLI transcripts.

## Checks

Run from the repository root. The first command should print nothing.

```sh
gofmt -l .
go vet ./...
go test ./...
```
