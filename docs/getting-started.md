# Getting started with hz

[Install](#install-hz) · [First review](#run-your-first-review) · [GitLab](#review-a-gitlab-merge-request) · [Workers](#configure-workers) · [Troubleshooting](#troubleshooting)

Using a [source build](#from-source) after v0.1.0? Run `hz serve --auto` and open **Guide** in the sidebar. Pick a goal to see the commands for your terminal and your Codex chat. You can copy each command and bookmark any step. The guide runs locally and never executes commands for you.

## Check Codex

Install Git and a current [Codex CLI](https://github.com/openai/codex). Check that the CLI is available and signed in.

```sh
git --version
codex --version
codex login status
```

If you’re signed out, run `codex login`. Local reviews need no changes to `config.toml`, MCP servers or extra model providers. Use a trusted Git repository with a configured Git author and at least one commit.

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
archive=hz_v0.1.0_darwin_arm64.tar.gz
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

   `hz init` installs the skill, creates `hz.yaml` if missing and adds `/runs/` to local Git exclusions. Check the detected base branch. For a new project you can use `hz init --base main --gate 'make test'` instead. Edit existing settings in `hz.yaml`. Flows with a checks step skip project checks if no gate is configured.

   `hz doctor` checks local files, Git and the required executables. It does not call a model or check provider access.

2. **In your browser**, open the address printed by `hz serve`. Leave that terminal running. The board discovers repositories as you submit work. You can also use `hz serve --local` or a [fixed repository list](config.example.yaml).

3. **In a new Codex session** in the same project, work as usual. When the changes are ready, send this command in chat.

   ```text
   $hz fix-and-review
   ```

   You can include uncommitted changes. The review covers commits since the merge base and the full working copies of selected files. Check those files for unrelated edits first. For a single review pass without automated fixes, send `$hz review`.

4. **On the board**, open the task. Select a graph node for its result or open **Findings**. By default, blocker and major findings go back to the original chat for fixes, up to six cycles. Keep that session open.

   If hz needs a decision, answer in the active terminal. If it closed, run `hz review <id>` in the project. Read the report with `hz report <id>`. After the cycle limit, choose **Finish manually** to close the task and retain outstanding findings.

## Review a GitLab merge request

Connect GitLab MCP to the original Codex session. Check that `origin` points to the target project and you can fetch the MR commit. In Codex, replace `<URL>` with the MR link.

```text
$hz review-mr <URL>
```

Tell Codex which issues to flag and how to phrase comments. Review the proposed wording and line numbers before approving publication. To resume the discussion, use `$hz comments <id>` in the original chat.

For your own changes, `$hz develop` prepares a draft MR after fixes. Direct CLI publication requires `HZ_GITLAB_URL` and `HZ_GITLAB_TOKEN`. Keep tokens out of YAML. See the [GitLab reference in Russian](11-flows.md#gitlab).

## Configure workers

All built-in flows use Codex by default. In **Flows**, open a flow and click a worker to edit its prompt, model and reasoning effort. Select **Decision** to change severity thresholds and cycle limits. Saving creates a personal flow shared across projects. Existing tasks keep their original flow snapshots.

To use OpenCode for the rules check in built-in templates, install it, sign in and add this to `~/.config/hz/workers.yaml`.

```yaml
rules:
  harness: opencode
  # model: provider/model
```

A saved flow in `~/.config/hz/flows/<name>.yaml` takes precedence over [worker defaults](workers.example.yaml). Check the effective flow with `hz flows fix-and-review` and its tools with `hz doctor --flow fix-and-review`. Run `hz flows` for the full list, including CLI-only flows.

## Troubleshooting

<details>
<summary>Codex cannot find $hz</summary>

Run `hz init --skill-only` and open a new Codex session. The skill defaults to `~/.codex/skills/hz/SKILL.md`. If you use `CODEX_HOME`, make sure both terminals use the same directory. Check that Codex can run `hz version`.

</details>

<details>
<summary>Workers cannot start</summary>

Run `hz doctor --flow fix-and-review` and `codex login status`. Check the model configured in the flow and your provider quota. Workers need permission to run the CLI, access the provider and create local Git worktrees. Review any permission request in Codex. Keep your sandbox enabled.

hz respects `XDG_CONFIG_HOME`, `CODEX_HOME`, `HZ_CODEX` and `HZ_OPENCODE`.

</details>

<details>
<summary>I updated hz but the dashboard or skill looks old</summary>

For Homebrew, run `brew update` and `brew upgrade hvarz/tap/hz`. For archive installs, replace the binary with a verified release. Run `hz init --skill-only --update-skill` to refresh the skill with a backup. Restart the dashboard and open a new Codex session. The English dashboard and interactive guide are available in source builds after v0.1.0.

</details>

## Privacy and permissions

The board listens on loopback. Keep it local. Task history under `runs/` can contain sensitive prompts, patches and logs. Workers use separate Git worktrees and may send code to your model provider. A worktree does not isolate untrusted commands. Review project checks and imported flows before running them.

The [Russian reference](README.md) includes an [offline guide](guide.html). Open the HTML file locally after cloning the repository.
