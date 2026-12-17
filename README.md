# hz

Run independent code reviews from the Codex conversation where you wrote the code. When you're ready, type `$hz fix-and-review`. Three workers review the same snapshot in parallel. One checks the code, one checks the requirements, and one checks the project rules. Your original Codex session handles the fixes.

Follow each review on a local dashboard, filter tasks by repository, and see which decisions need your input. The CLI, dashboard and built-in prompts are in Russian.

![The hz dashboard with sample tasks from two repositories](docs/screenshots/board.png)

## Install

You'll need Git and an authenticated [Codex CLI](https://github.com/openai/codex) on your PATH. OpenCode is optional. Workers use your CLI accounts and consume their model quotas.

### Homebrew

This repository doubles as a Homebrew tap. Specify its URL the first time.

```sh
brew tap hvarz/tap https://github.com/HvarZ/hz_factory.git
brew install hvarz/tap/hz
hz version
```

### Release archive

Download the archive for your platform and `SHA256SUMS` from [GitHub Releases](https://github.com/HvarZ/hz_factory/releases). Choose `darwin` for macOS or `linux` for Linux, and `arm64` for Apple silicon or ARM64, `amd64` for Intel or AMD x86-64. The archives are unsigned.

For example, on an Apple silicon Mac, run these commands in the download directory.

```sh
archive=hz_v0.1.0_darwin_arm64.tar.gz
grep "  $archive$" SHA256SUMS | shasum -a 256 -c - &&
  mkdir -p "$HOME/.local/bin" &&
  tar -xzf "$archive" -C "$HOME/.local/bin" ./hz
```

Make sure `~/.local/bin` is on your PATH.

### From source

Use the Go version in [go.mod](go.mod) or later.

```sh
git clone https://github.com/HvarZ/hz_factory.git
cd hz_factory
go install ./cmd/hz
```

Add your Go bin directory to PATH if needed. It usually lives at `~/go/bin`.

## Your first review

1. In a trusted Git repository with at least one commit, run the following commands.

   ```sh
   hz init
   hz doctor
   hz serve --auto
   ```

   `hz init` installs the Codex skill, creates `hz.yaml` if missing and excludes `/runs/` locally in Git. It detects the base branch from local refs. For an explicit base and test command, use `hz init --base main --gate 'make test'` on first setup. Edit an existing file directly. Without a gate, hz skips project checks.

   `hz doctor` checks the local setup without calling a model. It cannot verify provider access. Open the URL printed by `hz serve` and leave that terminal running. The board connects projects as you submit work.

2. Open a **new Codex session** in the same repository. Work as usual. When you're ready for review, type this in the conversation.

   ```text
   $hz fix-and-review
   ```

3. Follow the task on the board. The review covers commits since the merge base and the full working copies of files selected for submission. You can submit uncommitted changes. Check for unrelated edits in those files first.

   The skill hands fixes back to your current session. By default, blocker and major findings trigger another cycle, up to six cycles. Keep the session open. If hz needs a decision, run `hz review <id>` in the project terminal. Read the result with `hz report <id>`.

## Choose a flow

| In Codex | What happens |
| --- | --- |
| `$hz review` | Get a single review pass and a report. |
| `$hz fix-and-review` | Run checks, review and fix findings in the current session. |
| `$hz review-mr <GitLab MR URL>` | Review someone else's MR. Discuss the proposed comments in the original chat and approve them before posting. Requires GitLab MCP and Git fetch access. |
| `$hz develop` | Review and fix changes, then prepare a GitLab Draft MR for explicit publication from the CLI. |

The editor shows the two main templates and any flows you save. Run `hz flows` for the full list or `hz flows fix-and-review` for the effective YAML. Open **Сценарии** to edit prompts, models, edges and triage rules. A running task keeps its own flow snapshot.

![The fix-and-review graph showing three Codex workers and a decision node](docs/screenshots/flow.png)

## Configure workers

All built-in flows use Codex by default. Configure accounts and provider credentials in the harness CLI. To use OpenCode for the rules check, install and authenticate it, then add this to `~/.config/hz/workers.yaml`.

```yaml
rules:
  harness: opencode
  # model: provider/model
```

Run `hz doctor --flow fix-and-review` to check the selected tools. To change one flow, click its worker in the editor and save the flow. A saved flow has priority over the template and its user defaults.

| Location | Purpose |
| --- | --- |
| [graphs/](graphs/) and [prompts/](prompts/) | Built-in templates and worker instructions |
| [workers.yaml](docs/workers.example.yaml) in `~/.config/hz/` | Harness, model and reasoning for the code, task and rules roles in built-in templates |
| `~/.config/hz/flows/<name>.yaml` | Complete user flow, shared across projects |
| [config.yaml](docs/config.example.yaml) in `~/.config/hz/` | Optional fixed list of repositories for `hz serve` |
| `hz.yaml` in the project root | Base branch and optional shell command for the gate |

hz honors `XDG_CONFIG_HOME`, `CODEX_HOME`, `HZ_CODEX` and `HZ_OPENCODE`. Use `hz init --no-skill` for project setup alone or `hz init --skill-only` to install the skill outside a repository.

## Data and permissions

- The board listens on loopback. Keep it local. Run history, prompts, patches and model output under `runs/` can contain sensitive information.
- Workers use separate Git worktrees. Providers may receive source code and task details. Review project settings, shell commands and imported flows before running them. A worktree is not a security sandbox.
- GitLab integration is optional. Direct CLI publication uses `HZ_GITLAB_URL` and `HZ_GITLAB_TOKEN`. Keep tokens out of YAML. See the [GitLab instructions](docs/11-flows.md#gitlab) for the confirmation steps.

## Upgrade and contribute

For Homebrew, run `brew update` and `brew upgrade hvarz/tap/hz`. For archive installs, replace the binary with a verified release. Run `hz init --skill-only --update-skill` to refresh the skill with a backup. Restart the dashboard and open a new Codex session.

See [AGENTS.md](AGENTS.md) for development checks and [docs](docs/README.md) for the Russian guide and specifications. Open [guide.html](docs/guide.html) locally to read it offline.

## License

Original hz code is available under [0BSD](LICENSE). [Fira Code](internal/web/ui/static/fonts/fira-code/LICENSE.txt) and [Geist](docs/fonts/LICENSE-Geist.txt) retain their font licenses. Release archives include the relevant third-party notices.
