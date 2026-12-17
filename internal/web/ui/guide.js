'use strict';

const goal = document.getElementById('goal');
const steps = document.getElementById('steps');
const heading = document.getElementById('step-title');
const back = document.getElementById('back');
const next = document.getElementById('next');
const labels = ['Check Codex', 'Set up hz', 'Start review', 'See results'];
let current = 0;

function instructions(flow, index) {
  const mr = flow === 'review-mr';
  const fixes = flow === 'fix-and-review';
  const text = value => el('p', '', value);
  const command = (label, value) => el('div', 'example', el('span', 'muted', label), commandButton(value));
  switch (index) {
    case 0: return [
      'Check your Codex login',
      text('Open a terminal in a trusted Git repository with at least one commit. Check that Codex CLI is installed and signed in.'),
      command('Terminal', 'codex login status'),
      text('If you are signed out, run codex login. Use the same account that you normally use to write code.'),
      mr ? text('For this flow, connect GitLab MCP to your Codex session. You need access to read the MR and fetch commits from its origin.')
        : text('The default workers use Codex. You can skip MCP, OpenCode and changes to config.toml.')
    ];
    case 1: return [
      'Prepare the repository',
      text('Run these commands from the project root. The first installs the $hz skill and creates hz.yaml if it is missing. The second checks your local setup without calling a model.'),
      command('Terminal', 'hz init'),
      command('Terminal', 'hz doctor --flow ' + flow),
      text(mr ? 'Confirm that origin points to the GitLab project that owns the MR. The local check does not verify remote permissions.'
        : fixes ? 'Check the base branch in hz.yaml. To run project checks, set gate to your test command. Without a gate, hz skips these checks.'
        : 'Check the base branch in hz.yaml. The one-time review compares your changes against that branch and skips project checks.')
    ];
    case 2: return [
      'Start a new Codex session',
      text(mr ? 'Open Codex in the target repository. Replace <URL> with the GitLab merge request link and send the command in chat.'
        : 'Open Codex in the same repository and describe the task. Once the changes are ready, send the command in chat. You can include uncommitted files.'),
      command('Codex chat', '$hz ' + flow + (mr ? ' <URL>' : '')),
      text(mr ? 'Codex fetches the MR. Three workers review the same commit in separate worktrees. Keep this chat open to review the comments.'
        : 'Check that the selected files contain only the changes you want reviewed. Workers see the full contents of those files and commits since the merge base.')
    ];
    case 3: return [
      'Follow the task on the board',
      text('Open All tasks and select the task. Click a graph node for details or open Findings to see what the workers reported.'),
      text(mr ? 'Discuss draft comments in the original chat. Approve the exact wording and locations before Codex posts anything to GitLab.'
        : fixes ? 'Your original session handles fixes. By default, major and blocker findings trigger another cycle, up to six. If the task needs a decision, reply in the active terminal or run hz review <id> in the project.'
        : 'This flow stops after one pass. You can decide which findings to address in your original chat.'),
      command('Terminal · replace <id> with the task ID', 'hz report <id>')
    ];
  }
}

function render(focus = false) {
  const [title, ...content] = instructions(goal.value, current);
  const last = current === labels.length - 1;
  heading.textContent = title;
  document.getElementById('instructions').replaceChildren(...content);
  document.getElementById('position').textContent = 'Step ' + (current + 1) + ' of ' + labels.length;
  Array.from(steps.children).forEach((link, i) => {
    if (i === current) link.setAttribute('aria-current', 'step');
    else link.removeAttribute('aria-current');
  });
  back.disabled = current === 0;
  next.hidden = last;
  document.getElementById('board').hidden = !last;
  if (focus) heading.focus();
}

function restore() {
  const params = new URLSearchParams(location.search);
  const flow = params.get('flow');
  goal.value = Array.from(goal.options).some(o => o.value === flow) ? flow : 'fix-and-review';
  const step = Number(params.get('step'));
  current = Number.isInteger(step) && step >= 1 && step <= labels.length ? step - 1 : 0;
  render();
}

function showStep(index, focus = true) {
  current = index;
  history.pushState(null, '', '?flow=' + goal.value + '&step=' + (current + 1));
  render(focus);
}

labels.forEach((label, i) => {
  const link = el('button', '', el('span', '', '0' + (i + 1)), label);
  link.type = 'button';
  link.onclick = () => showStep(i);
  steps.append(link);
});
goal.onchange = () => showStep(0, false);
back.onclick = () => showStep(current - 1);
next.onclick = () => showStep(current + 1);
window.addEventListener('popstate', restore);
restore();
