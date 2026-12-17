# Getting started with hz

[Install](#install-hz) · [First review](#run-your-first-review) · [GitLab](#review-a-gitlab-merge-request) · [Workers](#configure-workers) · [Troubleshooting](#troubleshooting)

Run `hz serve --auto` and open **Guide** in the sidebar. Choose your writer and goal to see the commands for your terminal and chat. You can copy each command and bookmark any step. The guide runs locally and never executes commands for you.

## Choose a connector

Install Git and one CLI. Sign in with your usual account. Local reviews need no MCP setup. Start in a trusted Git repository with a configured Git author and at least one commit.

| CLI | Check access | Set as default | Chat command |
| --- | --- | --- | --- |
| [Codex](https://github.com/openai/codex) | `codex login status` | `hz init --writer codex` | `$hz` |
| [OpenCode 2](https://opencode.ai) | `opencode auth list` | `hz init --writer opencode` | `/hz` |
| [Claude Code](https://code.claude.com/docs/en/setup) | `claude auth status` | `hz init --writer claude` | `/hz` |

The writer is the chat that holds your task context and handles fixes. Each worker starts a separate CLI process. All three connectors support both roles. The optional terminal commands `hz new` and `hz attach` manage Codex sessions only.

## Install hz

### Homebrew

On macOS or Linux, add the tap once.

```sh
brew tap hvarz/tap https://github.com/HvarZ/hz_factory.git
brew install hvarz/tap/hz
hz version
```

### Release archive

Download your archive and `SHA256SUMS` from the [same release](https://github.com/HvarZ/hz_factory/releases). Choose `darwin` for macOS or `linux` for Linux. Use `arm64` for Apple silicon and ARM64, or `amd64` for Intel and AMD x86-64. The archives are unsigned.

For example, on an Apple silicon Mac, run these commands from the download folder. Adjust the filename to match your release.

```sh
archive=hz_v0.2.0_darwin_arm64.tar.gz
grep -F "  $archive" SHA256SUMS | shasum -a 256 -c - &&
  mkdir -p "$HOME/.local/bin" &&
  tar -xzf "$archive" -C "$HOME/.local/bin" ./hz
```

Add `~/.local/bin` to PATH and check `hz version`.

### From source

Use the Go version in [go.mod](../go.mod) or later. To try features that have not yet shipped in a release, build the main branch.

```sh
git clone https://github.com/HvarZ/hz_factory.git
cd hz_factory
go install ./cmd/hz
```

Add your Go bin directory to PATH if needed. It usually lives at `~/go/bin`.

## Run your first review

1. **In your project terminal**, run the following commands.

   ```sh
   hz init
   hz doctor
   hz serve --auto
   ```

   On first use, `hz init` detects your CLI. If several are installed, it asks which one to use. In scripts, specify `--writer` to avoid relying on detection order (Codex, OpenCode, Claude Code). This choice applies across projects and is stored in `~/.config/hz/writer`.

   The command installs the chat integration, creates `hz.yaml` if missing and adds `/runs/` to local Git exclusions. Check the detected base branch. For a new project you can use `hz init --base main --gate 'make test'` instead. Edit existing settings in `hz.yaml`. Flows with a checks step skip project checks if no gate is configured.

   `hz doctor` checks local files, Git and the required executables. It does not call a model or check provider access.

2. **In your browser**, open the address printed by `hz serve`. Leave that terminal running. The board discovers repositories as you submit work. You can also use `hz serve --local` or a [fixed repository list](config.example.yaml).

3. **In a new writer session** in the same project, work as usual. When the changes are ready, send `/hz fix-and-review` in OpenCode or Claude Code. In Codex, send the following.

   ```text
   $hz fix-and-review
   ```

   You can include uncommitted changes. The review covers commits since the merge base and the full working copies of selected files. Check those files for unrelated edits first. For a single review pass, use `review` in place of `fix-and-review`. The remaining examples use Codex syntax. Substitute `/hz` for `$hz` in the other chats.

4. **On the board**, open the task. Select a graph node for its result or open **Findings**. By default, blocker and major findings go back to the original chat for fixes, up to six cycles. Keep that session open.

   If hz needs a decision, answer in the active terminal. If it closed, run `hz review <id>` in the project. Read the report with `hz report <id>`. After the cycle limit, choose **Finish manually** to close the task and retain outstanding findings.

## Review a GitLab merge request

Connect GitLab MCP to the original writer session. Check that `origin` points to the target project and you can fetch the MR commit. In chat, replace `<URL>` with the MR link.

```text
$hz review-mr <URL>
```

Tell your writer which issues to flag and how to phrase comments. Review the proposed wording and line numbers before approving publication. To resume the discussion, use `$hz comments <id>` in the original chat.

For your own changes, `$hz develop` prepares a draft MR after fixes. Direct CLI publication requires `HZ_GITLAB_URL` and `HZ_GITLAB_TOKEN`. Keep tokens out of YAML. See the [GitLab reference in Russian](11-flows.md#gitlab).

## Configure workers

Built-in workers use your default writer connector and its CLI model unless overridden. **Connectors** shows detected CLI versions, chat command status and worker models. To use another writer in just one flow, install its command with `hz init --skill-only --writer claude` (for example), then select it on the Writer or initial snapshot node in **Flows**. In **Flows**, open a flow and click a worker to edit its prompt, model and reasoning effort. Select **Decision** to change severity thresholds and cycle limits. Saving creates a personal flow shared across projects. Existing tasks keep their original flow snapshots.

To use OpenCode for the rules check in built-in templates, install it, sign in and add this to `~/.config/hz/workers.yaml`.

```yaml
rules:
  harness: opencode
  # model: provider/model
```

For OpenCode, supply a model as `provider/model` when setting a reasoning effort. hz appends the selected variant as `#effort`. Claude Code uses `--effort`. Support depends on the model.

A saved flow in `~/.config/hz/flows/<name>.yaml` takes precedence over [worker defaults](workers.example.yaml). Check the effective flow with `hz flows fix-and-review` and its tools with `hz doctor --flow fix-and-review`. Run `hz flows` for the full list, including CLI-only flows.

## Troubleshooting

<details>
<summary>The chat command is missing</summary>

Run `hz init --skill-only --writer <name>` and restart the chat. Check that the session can run `hz version` and uses the same configuration directory as your terminal.

| Connector | Default file | Directory override |
| --- | --- | --- |
| Codex | `~/.codex/skills/hz/SKILL.md` | `CODEX_HOME` |
| OpenCode | `~/.config/opencode/commands/hz.md` | `XDG_CONFIG_HOME` |
| Claude Code | `~/.claude/skills/hz/SKILL.md` | `CLAUDE_CONFIG_DIR` |

</details>

<details>
<summary>Workers cannot start</summary>

Run `hz doctor --flow fix-and-review` and the access check for your CLI. Check the model configured in the flow and your provider quota. Workers need permission to run the CLI, access the provider and create local Git worktrees. Review any permission request in your chat. Keep your sandbox enabled.

Set `HZ_CODEX`, `HZ_OPENCODE` or `HZ_CLAUDE` to an executable path to override PATH lookup. Use `XDG_CONFIG_HOME` to change the base configuration directory.

</details>

<details>
<summary>I updated hz but the dashboard or skill looks old</summary>

For Homebrew, run `brew update` and `brew upgrade hvarz/tap/hz`. For archive installs, replace the binary with a verified release. Run `hz init --skill-only --update-skill` to refresh the skill with a backup. Restart the dashboard and open a fresh chat.

</details>

## Privacy and permissions

The board listens on loopback. Keep it local. Task history under `runs/` can contain sensitive prompts, patches and logs. Workers use separate Git worktrees and may send code to your model provider. A worktree does not isolate untrusted commands. Review project checks and imported flows before running them.

The [Russian reference](README.md) includes an [offline guide](guide.html). Open the HTML file locally after cloning the repository.
