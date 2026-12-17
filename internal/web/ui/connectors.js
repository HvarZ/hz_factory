'use strict';

const list = document.getElementById('connectors');
function connectorCard(c) {
  const active = c.id === connectorRegistry.writer;
  const version = c.installed ? (c.version ? 'v'+c.version : 'Version unknown') : 'CLI missing';
  const header = el('header','',pixelBot(c.id),el('h2','',c.name),
    active ? el('span','default','Default writer') : null,
    el('span',c.installed ? 'detected' : 'missing',version));
  const roles = [c.writer && 'Writer', c.worker && 'Worker', c.terminal && 'New / attach'].filter(Boolean);
  const fields = el('dl','');
  for (const [label,value] of [
    ['Roles',roles.join(' · ')],
    ['Chat command',c.command+' · '+c.skill],
    ['Worker models',c.models?.join(', ') || 'No workers in flows']
  ]) fields.append(el('div','',el('dt','',label),el('dd','',value)));
  const actions = el('details','',el('summary','','Setup commands'));
  const init = 'hz init --writer '+c.id;
  const skill = init+' --skill-only'+(c.skill==='Custom or outdated'?' --update-skill':'');
  const install = el('a','','Install '+c.name+' ↗');
  install.href = {codex:'https://github.com/openai/codex',opencode:'https://opencode.ai',claude:'https://code.claude.com/docs/en/setup'}[c.id];
  actions.append(install,commandButton(init,'Use for built-in flows'),
    commandButton(skill,c.skill==='Custom or outdated'?'Back up and update command':'Install chat command only'));
  return el('article','',header,fields,actions);
}
fetch('/api/connectors').then(res=>{
  if (!res.ok) throw Error();
  return res.json();
}).then(items=>list.replaceChildren(...items.map(connectorCard)))
  .catch(()=>{list.textContent='Could not check connectors. Reload to retry.';});
