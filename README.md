# hz

Start a code review in the Codex chat where you wrote the code. Type `$hz fix-and-review` when you’re ready. Three independent workers check the code, the requirements and the project rules. Your original session handles the fixes.

Follow reviews across repositories on one local board.

![Task board showing reviews that need your input, work in progress and completed tasks](docs/screenshots/board.png)

## Install

You need Git and a signed-in [Codex CLI](https://github.com/openai/codex). Local reviews work with the default Codex configuration. OpenCode is optional.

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

Open the printed URL to follow reviews. In a **new Codex session**, choose a flow.

| Send in Codex | Result |
| --- | --- |
| `$hz fix-and-review` | Review changes and fix issues in the same chat |
| `$hz review` | Get a report after one pass |
| `$hz review-mr <URL>` | Review a GitLab MR and approve comments before posting via GitLab MCP |

Open **Flows** to change prompts, models and review cycles. For the English interface and interactive **Guide**, [build from source](docs/getting-started.md#from-source). The v0.1.0 release uses Russian.

![Flow editor showing three parallel Codex workers and a loop back to the writer](docs/screenshots/flow.png)

Workers use your model quota and may send code to your provider. [Setup and privacy](docs/getting-started.md) · [Contributing](AGENTS.md) · [0BSD license](LICENSE)
