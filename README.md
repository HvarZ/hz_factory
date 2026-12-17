# hz

Start a review in the chat where you wrote the code. Choose Codex, OpenCode or Claude Code. Three independent workers check the code, the requirements and the project rules. Your original session handles the fixes.

Follow reviews across repositories on one local board.

![Task board showing reviews that need your input, work in progress and completed tasks](docs/screenshots/board.png)

## Install

Install Git and sign in to [Codex CLI](https://github.com/openai/codex), [OpenCode 2](https://opencode.ai) or [Claude Code](https://code.claude.com/docs/en/setup). One CLI is enough.

```sh
brew tap hvarz/tap https://github.com/HvarZ/hz_factory.git
brew install hvarz/tap/hz
```

[Other installation options](docs/getting-started.md#install-hz) · [First review](docs/getting-started.md#run-your-first-review) · [Releases](https://github.com/HvarZ/hz_factory/releases)

## Try it

From a trusted Git repository, run the following commands.

```sh
hz init
hz doctor
hz serve --auto
```

Open the printed URL for the interactive **Guide**. Start a fresh chat in the project. Use `$hz` in Codex or `/hz` in OpenCode and Claude Code.

| Codex | OpenCode or Claude Code | Result |
| --- | --- | --- |
| `$hz fix-and-review` | `/hz fix-and-review` | Review changes and fix issues in the same chat |
| `$hz review` | `/hz review` | Get a report after one pass |
| `$hz review-mr <URL>` | `/hz review-mr <URL>` | Review a GitLab MR and approve comments before posting via GitLab MCP |

Check your setup in **Connectors**. Open **Flows** to mix tools, edit prompts or adjust review cycles.

![Flow editor showing Codex, Claude Code and OpenCode workers and a loop back to the writer](docs/screenshots/flow.png)

Workers use your model quota and may send code to your provider. [Setup and privacy](docs/getting-started.md) · [Contributing](AGENTS.md) · [0BSD license](LICENSE)
