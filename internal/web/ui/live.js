'use strict';

const byId = id => document.getElementById(id);
const path = location.pathname.split('/').map(decodeURIComponent);
const repo = path[1] === 'repos' ? path[2] : '';
const id = path.at(-1);
const api = '/api' + location.pathname;
const filter = byId('repo-filter');
const qs = new URLSearchParams(location.search);
const views = ['overview', 'history', 'issues'];
let view = views.includes(qs.get('view')) ? qs.get('view') : 'overview';
let selected = qs.get('step') || '';
let tab = qs.get('tab') || 'events';
let roundChoice = Number(qs.get('round')) || 0;
let graphNode = qs.get('node') || '';
let board, run, loopNodes = new Set();
const warnings = new Map();
const names = { writer: 'Writer', gate: 'Проверки', 'review.astra': 'Код', 'review.code': 'Код', 'review.task': 'Задача', 'review.rules': 'Правила', 'review.codex': 'Задача', 'review.opencode': 'Воркер', triage: 'Решение' };
const states = { running: 'работает', ok: 'готово', error: 'ошибка', pass: 'пройден', fail: 'не пройден', done: 'готово', continue: 'нужны правки' };
const remarks = { open: 'открыто', fixed: 'ждёт проверки', declined: 'отклонено', confirmed: 'исправлено', accepted: 'объяснение принято', disputed: 'спор', escalated: 'нужно решение' };
const labels = { events: 'Лента', result: 'Результат', prompt: 'Промпт', gate: 'Лог проверок', stderr: 'Ошибки' };

function el(tag, cls, ...content) {
  const node = document.createElement(tag);
  if (cls) node.className = cls;
  node.append(...content.filter(x => x !== undefined && x !== null));
  return node;
}
function button(text, fn, cls = 'btn btn-mini') {
  const node = el('button', cls, text);
  node.type = 'button';
  node.addEventListener('click', fn);
  return node;
}
function link(row, cls, ...content) {
  const node = el('a', cls, ...content);
  node.href = (row.repo ? '/repos/' + encodeURIComponent(row.repo) : '') + '/runs/' + encodeURIComponent(row.id);
  return node;
}
function pill(cls, text) {
  return el('span', 'pill s-' + cls, el('i', 'dot'), text);
}
let projectNames = new Map();
function displayName(name) {
  return projectNames.get(name) || run?.label || name || board?.repo;
}
function projectCommand() {
  if (id && run) return run.command;
  const projects = board?.repositories || [];
  if (!id && !projects.length) return board?.binary;
  const name = id ? repo : filter.value;
  return projects.find(p => p.name === name)?.command || (!id && projects.length === 1 ? projects[0].command : '');
}
function command(value) {
  const prefix = projectCommand();
  if (!prefix) return el('p','muted','Сначала выбери репозиторий на доске.');
  const short = value;
  value = value.replace(/^hz/, () => prefix);
  if (short.startsWith('hz review ')) return commandButton(value,'Продолжить в терминале',short);
  if (short.startsWith('hz finish ')) return commandButton(value,'Завершить вручную в терминале',short);
  const code = el('code', '', value);
  const copy = button('Копировать', async () => {
    try {
      await navigator.clipboard.writeText(value);
      copy.textContent = 'Скопировано';
      setTimeout(() => { copy.textContent = 'Копировать'; }, 1800);
    } catch {
      window.getSelection().selectAllChildren(code);
      copy.textContent = 'Текст выделен';
    }
  });
  return el('div', 'command', code, copy);
}
function section(title, ...children) {
  return el('section', 'block', el('div', 'section-title', el('h2', '', title)), ...children);
}
function time(date) {
  return new Date(date).toLocaleTimeString('ru-RU', { hour12: false });
}
function dateTime(date) {
  return new Date(date).toLocaleString('ru-RU', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
}
function stageDefinition(id) {
  const g=run?.graph,n=g?.nodes?.[id];
  return n ? {...g.presets?.[n.preset],...n} : {};
}
function stageType(id) { return stageDefinition(id).kind || id; }
function shortStageName(node) {
  return Object.hasOwn(names,node) ? names[node] : node;
}
function nameOf(node) {
  const n=stageDefinition(node);
  if(mrStart(run?.graph,node,n))return run.state.codex_comments?'Твой Codex':'GitLab MR';
  if(n.uses)return n.uses==='gitlab.draft'?'Draft MR':'Комментарии к MR';
  if(n.kind==='triage')return n.mode==='collect' && run.graph.source!=='mr'?'Сбор замечаний':'Решение';
  if(n.kind==='source')return 'Версия кода';
  if(n.kind==='harness' && n.session!=='persistent')return 'Воркер · '+workerName(node,n.harness);
  return shortStageName(node);
}
function active(row) {
  return row.active || (row.steps || []).filter(s => s.status === 'running').map(s => s.node);
}
function short(row) {
  const key = row.title?.match(/^[A-Z][A-Z0-9]+-\d+\b/);
  return key ? key[0] : row.id.slice(14);
}
function titleOf(row) {
  const title = row.title || row.id;
  const text = title.replace(/^[A-Z][A-Z0-9]+-\d+\b[\s.:–—-]*/, '') || row.description?.trim().split('\n')[0] || title;
  const sentence = text.split(/[.!?]\s/)[0];
  // Не оставляем оборванное уточнение в заголовке карточки.
  const phrase = sentence.split(/, | для | чтобы | при | после | — /u)[0];
  return sentence.length > 42 && phrase.length >= 20 && phrase.length <= 42 ? phrase : compact(sentence || title,42);
}
function compact(text, max) {
  text = text.replace(/\s+/g,' ').trim();
  if (text.length <= max) return text;
  const prefix = text.slice(0,max-1);
  const end = prefix.lastIndexOf(' ');
  return (end > max*.6 ? prefix.slice(0,end) : prefix)+'…';
}
function status(row) {
  switch (row.status) {
    case 'writing': return active(row).length ? ['active','running','пишет'] : ['waiting','waiting','ждёт сдачи'];
    case 'review': return ['active','running','на ревью'];
    case 'waiting': return row.pending_writer ? ['active','running','ждёт writer'] : ['waiting','waiting','ждёт решения'];
    case 'taken': return ['waiting','waiting','у тебя'];
    case 'done': return ['closed','ok',row.outcome === 'manual' ? 'Завершена вручную' : 'готово'];
    case 'cancelled': return ['closed','aborted','отменена'];
    default: return ['waiting','neutral',row.status || 'статус неизвестен'];
  }
}
function badge(row) { const [,cls,label] = status(row); return pill(cls, label); }

function renderBoard() {
  if (!board) return;
  const query = byId('search').value.toLowerCase().trim();
  const rows = board.runs.filter(row => !filter.value || row.repo === filter.value);
  const filtered = rows.filter(row => [row.id, row.title, row.description, row.flow, displayName(row.repo)].join(' ').toLowerCase().includes(query));
  renderRepoName();
  byId('first').hidden = rows.length !== 0 || !!query || !!board.warnings?.length;
  const first = !byId('first').hidden;
  byId('task-board').classList.toggle('new-board', first);
  if (first) byId('example').replaceChildren(commandButton('$hz fix-and-review'));
  byId('task-board').replaceChildren(...[['waiting','Ждут меня'],['active','В работе'],['closed','Завершённые']].map(([cls,title]) => {
    const rows = filtered.filter(row => status(row)[0] === cls);
    const col = el('section', 'board-column ' + cls, el('header', 'board-column-head',
      pixelBot({waiting:'writer',active:'codex',closed:'opencode'}[cls]),
      el('h2', '', title), el('span','board-count', String(rows.length))));
    if (!first && !rows.length) col.append(el('p','board-empty', query ? 'Совпадений нет' : 'Пока нет задач'));
    for (const row of rows) {
      const title = titleOf(row);
      const a = link(row, 'card-link', title);
      a.setAttribute('aria-label', (row.repo ? displayName(row.repo) + ' · ' : '') + row.id + ' · ' + title);
      const desc = row.description && !row.description.startsWith(title.replace(/…$/, '')) ? row.description : '';
      const detail = active(row).map(shortStageName).join(' · ') || (row.status === 'waiting' && row.reason) || desc;
      const card = el('article', 'board-card',
        el('div','board-card-head', el('span','mono',short(row)),badge(row)),
        el('h3','',a),detail ? el('p','card-preview',detail) : null,
        el('div','board-card-meta',el('span','',[displayName(row.repo),row.flow].filter(Boolean).join(' · ')),el('time','',dateTime(row.updated))));
      col.append(card);
    }
    return col;
  }));
}

function renderRepoName() {
  byId('repo').textContent = displayName(repo || filter.value) || (board.repositories.length > 1 ? 'Все репозитории' : board.repositories[0]?.name || '');
}

function renderList(data) {
  const names = new Map();
  for (const p of data.repositories) {
    const others = p.label ? data.repositories.filter(other => other !== p && other.label === p.label) : [];
    let label = p.label || p.name || data.repo;
    if (others.length) label = p.parent + '/' + label;
    if (others.some(other => other.parent === p.parent)) label += ' · ' + p.name.slice(0,6);
    names.set(p.name, label);
  }
  const changed = names.size !== projectNames.size || [...names].some(([k,v]) => projectNames.get(k) !== v);
  projectNames = names;
  if (!id && changed) {
    const previous = board ? filter.value : qs.get('repo');
    filter.replaceChildren(new Option('Все репозитории',''));
    for (const p of data.repositories) filter.add(new Option(displayName(p.name),p.name));
    if (data.repositories.some(p => p.name === previous)) filter.value = previous;
    filter.hidden = data.repositories.length < 2;
  }
  board = data;
  if (id) {
    renderRepoName();
    if (changed && run) renderRun(run);
  } else {
    byId('board-page').hidden = false;
    byId('loading').hidden = true;
    renderBoard();
  }
}

function showView(next) {
  view = next;
  renderContent();
}
function syncView() {
  const params = new URLSearchParams({view});
  if (view === 'history') {
    if (selected) params.set('step',selected);
    params.set('tab',tab);
  }
  if (roundChoice) params.set('round',roundChoice);
  if (graphNode) params.set('node',graphNode);
  history.replaceState(null,'','?' + params);
  document.querySelectorAll('[data-view]').forEach(btn => {
    const on = btn.dataset.view === view;
    btn.setAttribute('aria-pressed',String(on));
    byId(btn.dataset.view).hidden = !on;
  });
}
function chooseStep(index) {
  const s = run.state.steps[index];
  selected = String(index);
  tab = ['gate','command'].includes(stageType(s.node)) ? 'gate' :
    s.status === 'running' || s.mode === 'interactive' || stageType(s.node) === 'source' ? 'events' :
    s.status === 'error' ? 'stderr' : 'result';
  showView('history');
}

function elapsed(s) {
  if (s.mode === 'external') return '';
  const ms = (s.ended ? Date.parse(s.ended) : Date.now()) - Date.parse(s.started);
  if (!Number.isFinite(ms) || ms < 0 || (!s.ended && s.status !== 'running')) return '';
  if (ms < 1000) return '<1 с';
  const sec = Math.floor(ms / 1000);
  return (sec >= 60 ? Math.floor(sec/60)+' мин ' : '') + sec%60+' с';
}
function stepTiming(s) {
  return [time(s.started), elapsed(s), s.attempt > 1 ? 'Попытка '+s.attempt : ''].filter(Boolean).join(' · ');
}
// Модель может долго не присылать событий. Обновляем только часы.
if (id) setInterval(() => {
  if (!run || document.hidden) return;
  for (const item of document.querySelectorAll('[data-timer]')) {
    const s = run.state.steps?.[item.dataset.timer];
    if (s?.status !== 'running') continue;
    const caption = item.querySelector('.node-detail');
    if (caption) caption.textContent = stepCaption(s);
    else item.textContent = item.classList.contains('event-duration') ? elapsed(s) : stepTiming(s);
  }
},1000);

function stepTone(s) {
  if (!s) return '';
  if (s.status === 'running') return 'running';
  if (['fail','error','continue'].includes(s.status) || /^(request_changes|done · (круги|спор))/.test(s.summary)) return 'warning';
  return 'ok';
}
function stepText(s) {
  return (s.summary || states[s.status] || s.status)
    .replace(/^request_changes/,'Нужны правки').replace(/^approve/,'Одобрено')
    .replace(/^continue · /,'Нужны правки · ').replace(/^done · сошлось/,'Ревью завершено')
    .replace(/^done · /,'').replace(/^всё зелёное$/,'Проверки пройдены')
    .replace(/^исправил /,'Исправлено ').replace(/, отклонил 0$/, '').replace(/, отклонил /,', отклонено ');
}
function stepCaption(s) {
  const duration = elapsed(s).replace(/ мин .*$/, ' мин');
  const suffix = duration ? ' · '+duration : '';
  if (s.summary?.startsWith('request_changes')) return 'Правки'+suffix;
  if (s.summary?.startsWith('approve')) return 'Одобрено'+suffix;
  if (s.status === 'running') return 'В работе'+suffix;
  if (s.summary?.startsWith('исправил ')) return s.summary.split(',')[0].replace('исправил','Исправлено');
  if (s.status === 'pass') return 'Пройдены';
  if (s.status === 'fail') return 'Не пройдены';
  if (s.status === 'error') return 'Ошибка';
  if (s.status === 'continue') return 'Нужны правки';
  return stepText(s);
}

// Номер цикла меняет только переход continue из узла «Решение».
// В цикл входят узлы, достижимые с обеих сторон этого перехода:
// от writer по ходу графа и от решения против направления связей.
function reviewLoop(graph) {
  if (!Array.isArray(graph?.edges)) return new Set();
  const loop = graph.edges.find(e => e.when === 'continue' && stageType(e.from) === 'triage');
  if (!loop) return new Set();
  function walk(start, reverse) {
    const seen = new Set(start);
    for (const id of seen) {
      for (const e of graph.edges) {
        if (reverse) {
          if (dest(e).includes(id)) seen.add(e.from);
        } else if (e.from === id) {
          for (const next of dest(e)) seen.add(next);
        }
      }
    }
    return seen;
  }
  const forward = walk(dest(loop),false);
  const backward = walk([loop.from],true);
  return new Set([...forward].filter(id => backward.has(id)));
}

function loopControls(rounds,round) {
  const tabs = el('div','rounds',el('span','','Цикл'));
  tabs.setAttribute('role','group');
  tabs.setAttribute('aria-label','Цикл');
  for (const value of rounds) {
    const btn = button(String(value),() => {
      roundChoice = value === run.state.round ? 0 : value;
      showView('overview');
      const active = byId('overview').querySelector('.round-choice[aria-pressed=true]');
      active?.focus({preventScroll:true});
    },'round-choice');
    btn.setAttribute('aria-label','Цикл '+value);
    btn.setAttribute('aria-pressed',String(round === value));
    tabs.append(btn);
  }
  return tabs;
}

function roundGraph() {
  const st = run.state, steps = st.steps || [];
  const graph = run.graph?.nodes && Array.isArray(run.graph.edges) ? run.graph : {nodes:Object.fromEntries(steps.map(s => [s.node,{}])),edges:[]};
  const rounds = [...new Set(steps.filter(s => loopNodes.has(s.node)).map(s => s.round))];
  if (loopNodes.size && !rounds.includes(st.round)) rounds.push(st.round);
  rounds.sort((a,b) => a-b);
  if (rounds.length < 2 || !rounds.includes(roundChoice)) roundChoice = 0;
  const round = roundChoice || st.round;
  const indices = new Map();
  steps.forEach((s,i) => {
    if (!loopNodes.has(s.node) || s.round === round) indices.set(s.node,i);
  });
  const canvas = el('div','graph-panel');
  const section = el('section','run-graph',canvas);
  const pending = round === st.round ? st.pending_writer : '';
  const stepOf = id => steps[indices.get(id)];
  drawGraph(canvas,graph,{
    loop:rounds.length > 1 ? {nodes:loopNodes,controls:loopControls(rounds,round)} : null,
    node(id) {
      const n = stageDefinition(id), s = stepOf(id);
      const start=mrStart(graph,id,n);
      const role = n.session === 'persistent' || (start && st.codex_comments) ? 'writer' : ['opencode','codex'].includes(n.harness) ? n.harness : '';
      const upcoming = (!loopNodes.has(id) || round === st.round) && ['writing','review'].includes(st.status);
      let detail = upcoming ? 'Ожидает' : 'Без запуска';
      if (s) detail = stepCaption(s);
      if (start && s?.status==='ok') detail='Версия MR получена';
      if (n.comments && s?.result === 'done') {
        const comments = st.publication?.comments || [];
        const sent = comments.filter(c => c.sent).length;
        if (sent) detail = 'Отправлено · '+sent;
        else if (st.status === 'waiting' && comments.length) detail = 'Черновики · '+comments.length;
        else detail = 'Без комментариев';
      }
      if (pending === id) detail = 'Ждём writer';
      return {name:nameOf(id).replace(/^Воркер · /,''),role,detail,selected:id === graphNode,
        state:pending === id ? 'warning' : stepTone(s),disabled:!s && pending !== id,hint:s ? stepText(s) : detail};
    },
    edgeState(i,to) {
      const edge = graph.edges[i];
      // Вход и выход из цикла срабатывают один раз за задачу.
      const inside = loopNodes.has(edge.from) && loopNodes.has(to);
      const source = inside ? stepOf(edge.from) : steps.findLast(s => s.node === edge.from && s.ended);
      if (!source?.ended || (edge.when ? edge.when !== source.result : ['fail','error'].includes(source.result))) return 'inactive';
      const reached = steps.some(s => s.node === to &&
        (!inside || s.round === source.round + (source.result === 'continue' ? 1 : 0)) &&
        Date.parse(s.started) >= Date.parse(source.ended));
      return reached || pending === to ? stepTone(source) : 'inactive';
    },
    choose(key) {
      graphNode = key === graphNode ? '' : key;
      const scroll = [canvas.scrollLeft,canvas.scrollTop];
      const next = roundGraph();
      section.replaceWith(next);
      next.querySelector('.graph-panel').scrollTo(...scroll);
      syncView();
    }
  });
  for (const node of canvas.querySelectorAll('.graph-node.running')) {
    node.dataset.timer = indices.get(node.dataset.node);
  }
  const step = stepOf(graphNode);
  if (step) {
    const index = indices.get(graphNode);
    const timing = el('span','muted',stepTiming(step));
    if (step.status === 'running') timing.dataset.timer = index;
    const text = el('div','',el('strong','',nameOf(graphNode)),timing,
      el('p','',stepText(step)));
    section.append(el('div','step-info',text,button(step.status === 'running' ? 'Ход работы' : 'Подробнее',() => chooseStep(index))));
  } else if (graphNode && pending === graphNode) {
    section.append(el('p','muted','Ждём отчёт из исходной сессии Codex.'));
  }
  return section;
}
function renderRun(data) {
  run = data;
  loopNodes = reviewLoop(data.graph);
  const st = data.state;
  const task = st.packet?.task?.trim() || st.title || st.id;
  const [first,...rest] = task.split('\n');
  const title = titleOf({...st,title:first.replace(/^#\s*/,''),description:rest.join('\n').trim()});
  const properties = el('dl'); properties.id = 'properties';
  for (const [k,v] of [['ID',id],['Репозиторий',repo ? displayName(repo) : st.repo],['Базовая ветка',st.base],['Ветка задачи',st.branch],['Рабочий каталог',st.worktree],['Создана',dateTime(st.created)],['Обновлена',dateTime(st.updated)]]) {
    properties.append(el('dt','',k),el('dd','',v));
  }
  const chevron = svg('svg',{width:10,height:6,viewBox:'0 0 10 6','aria-hidden':true});
  chevron.append(svg('path',{fill:'currentColor',d:'M0 0h2v2H0zM8 0h2v2H8zM2 2h2v2H2zM6 2h2v2H6zM4 4h2v2H4z'}));
  const context = el('details','context',el('summary','','Свойства',chevron));
  context.open = !!byId('head').querySelector('details[open]');
  const panel = el('div','properties-panel',properties);
  context.append(panel);
  for (const [label,items] of [['Критерии',st.packet.criteria],['Проверки',st.packet.proofs],['Границы изменений',st.packet.scope],['Допущения writer',st.assumptions]]) {
    if (items?.length) panel.append(section(label,el('ul','',...items.map(x => el('li','',x)))));
  }
  const heading = el('div','task-heading',el('h1','run-title',title),badge(st));
  const description = el('p','task-description',task);
  const meta = el('div','task-meta');
  const flow = st.flow || data.graph?.graph;
  if (flow) {
    const params = new URLSearchParams({name:flow});
    if (st.flow_yaml) {
      params.set('run',id);
      if (repo) params.set('repo',repo);
    }
    const link = el('a','scenario-link',data.graph?.title || flow);
    link.href = '/flows?'+params;
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
    link.title = 'Открыть сценарий запуска в новом окне';
    meta.append(el('span','scenario-label','Сценарий ',link));
  }
  meta.append(context);
  document.title = [short(st),repo && displayName(repo),'hz'].filter(Boolean).join(' · ');
  byId('crumb-run').textContent = '/  ' + (repo ? displayName(repo) + '  /  ' : '') + short(st);
  byId('head').replaceChildren(heading,description,meta);
  byId('issue-count').textContent = reviewIssues(data).length;
  byId('loading').hidden = true;
  byId('run-page').hidden = false;
  renderContent();
}

function draftKey(sha) {
  return 'hz-draft-'+location.pathname+'-'+sha;
}
function savedDraft(sha) {
  try {return JSON.parse(sessionStorage.getItem(draftKey(sha))) || {};} catch {return {};}
}
function saveDraft(sha,items) {
  try {sessionStorage.setItem(draftKey(sha),JSON.stringify(items));} catch {}
}
function encodeSelection(values) {
  let encoded='';
  for(const v of new TextEncoder().encode(JSON.stringify(values)))encoded+=String.fromCharCode(v);
  return btoa(encoded).replaceAll('+','-').replaceAll('/','_').replace(/=+$/,'');
}

function draftMR(st) {
  const p=st.publication;
  const box=section('Draft MR');
  if(p.url || st.status!=='waiting'){
    box.append(el('p','',p.url||'Публикация отменена.'));
    return box;
  }
  const saved=savedDraft(p.sha);
  const output=el('div','draft-command');
  const inputs={};
  function refreshDraft(){
    const values={title:inputs.title.value,body:inputs.body.value};
    saveDraft(p.sha,{title:{text:values.title},body:{text:values.body}});
    output.replaceChildren(values.title.trim()
      ? command('hz publish --confirm --selection '+encodeSelection(values)+' '+id)
      : el('p','muted','Введи заголовок.'));
  }
  for(const [key,label] of [['title','Заголовок'],['body','Описание']]){
    const input=el('textarea');
    input.rows=key==='title'?1:5;
    input.value=saved[key]?.text??p[key];
    input.oninput=refreshDraft;
    inputs[key]=input;
    box.append(el('label','draft-item',label,input));
  }
  box.append(el('p','muted','Правки хранятся в этой вкладке. Для отправки выполни команду в терминале.'),output);
  refreshDraft();
  return box;
}

const severityOrder = ['blocker','major','minor','nit'];
function findingsSummary(ledger) {
  function open(severity='') {
    Object.assign(issueFilters,{state:'all',severity,node:''});
    showView('issues');
    byId('run-page').querySelector('.record-nav').scrollIntoView({block:'nearest'});
  }
  const bar = el('div','findings-summary');
  const totals = el('div','finding-groups');
  for (const severity of severityOrder) {
    const count = ledger.filter(m => m.severity === severity).length;
    if (count) totals.append(button(severity+' '+count,() => open(severity),'priority '+severity));
  }
  bar.append(totals,button('Все замечания →',() => open(),'btn btn-mini btn-ghost'));
  return bar;
}

function overview() {
  const st = run.state;
  const box = byId('summary');
  const old = box.querySelector('.graph-panel');
  const scroll = [old?.scrollLeft || 0,old?.scrollTop || 0];
  box.replaceChildren();
  box.append(roundGraph());
  box.querySelector('.graph-panel').scrollTo(...scroll);
  if (run.ledger?.length || st.publication?.comments?.length) box.append(findingsSummary(reviewIssues(run)));
  const open = (run.asks || []).filter(q => q.state === 'open');
  if (!['done','cancelled'].includes(st.status)) {
    for (const q of open) {
      box.append(el('section','question',el('h2','','Нужен твой ответ'),el('p','',q.text),
        el('ol','',...(q.options || []).map(o => el('li','',o))),
        el('p','', 'Ответь в терминале, где запущен цикл. Если терминал закрыт, продолжи задачу.'),
        command('hz review ' + id)));
    }
  }
  if (st.publication?.kind==='gitlab.draft') box.append(draftMR(st));
  else if (st.publication?.kind==='gitlab.comments') {
    if(st.publication.url)box.append(el('p','muted',st.publication.url));
    else if(st.status==='done')box.append(el('p','muted','Ревью завершено без публикации.'));
  }
  else if (st.status === 'taken') {
    box.append(command('hz finish ' + id));
    if (!st.external) box.append(command('hz review ' + id));
  }
  else if (st.pending_writer) box.append(el('p','muted','Ждём отчёт writer. Если работа остановилась, продолжи в исходной сессии Codex с ID '+id+'.'));
  else if (status(st)[0] === 'waiting' && !open.length) {
    if (st.reason) box.append(el('p','',st.reason));
    box.append(command('hz review ' + id));
  }
  const answers = (run.asks || []).filter(q => q.state === 'answered');
  if (answers.length) box.append(section('Ответы в терминале',...answers.map(q => el('details','context',el('summary','',q.answer),el('p','',q.text)))));
}

const issueFilters = {state:'all',severity:'',node:''};
const settled = issue => ['confirmed','accepted'].includes(issue.state);

function reviewIssues(data) {
  const ledger = data.ledger || [];
  const known = new Set(ledger.map(m => m.id));
  const extra = (data.state.publication?.comments || []).filter(c => !known.has(c.id));
  return ledger.concat(extra.map(c => ({
    id:c.id, file:c.file, line:c.line, title:compact(c.body,100), rationale:c.body
  })));
}

// Сохраняем отдельные выводы воркеров. Место с несколькими замечаниями
// занимает позицию самого серьёзного из них.
function byLocation(issues) {
  const groups = new Map();
  const rank = m => m.severity ? severityOrder.indexOf(m.severity) : severityOrder.length;
  for (const m of [...issues].sort((a,b) => rank(a)-rank(b))) {
    const key = m.file && m.line ? m.file+':'+m.line : m.id;
    if (!groups.has(key)) groups.set(key,[]);
    groups.get(key).push(m);
  }
  return Array.from(groups.values());
}

function inlineCode(text) {
  return text.split(/`([^`\n]+)`/).map((part,i) => i%2 ? el('code','',part) : part);
}

function issueCard(issue,review,comment,atLine,reportOnly) {
  const location = (issue.file || '') + (issue.line ? ':'+issue.line : '');
  const name = issue.node ? nameOf(issue.node).replace(/^Воркер · /,'') : '';
  const role = stageDefinition(issue.node).harness;
  const mark = el('span','priority '+(issue.severity || ''),issue.severity);
  const file = el('span','finding-file',location.split('/').at(-1));
  file.title = location;
  const worker = el('span','finding-worker',['opencode','codex'].includes(role) ? pixelBot(role) : null,name);
  const place = el('span','finding-place',file);
  if (loopNodes.has(issue.node)) place.append(el('span','','Цикл '+issue.round));
  if (atLine > 1) place.append(el('span','same-line',atLine+' на этой строке'));
  if (comment?.sent) place.append(pill('ok','Отправлено'));
  else if (reportOnly) place.append(el('span','','Только отчёт'));
  const title = el('span','finding-main',el('strong','',...inlineCode(issue.title)),place);
  const head = el('summary','',mark,title,worker);
  if (!review) {
    const status = settled(issue) ? 'ok' : ['fixed','declined'].includes(issue.state) ? 'running' : 'waiting';
    head.append(el('span','finding-state',pill(status,remarks[issue.state] || issue.state)));
  }
  head.append(el('span','finding-chevron'));
  const card = el('details','finding',head);
  card.dataset.issue = issue.id;
  const body = el('div','finding-body');
  if (location) body.append(el('code','finding-path',location));
  for (const [key,value] of [['В чём проблема',issue.rationale],['Как исправить',issue.suggested_fix],['Writer',issue.writer],['Воркер',issue.reviewer]]) {
    if (value) body.append(el('h3','',key),el('p','',...inlineCode(value)));
  }
  if (comment?.sent) body.append(el('h3','','Отправлено в GitLab'),el('p','',comment.body));
  if (issue.history?.length) {
    const history = el('ol','finding-history');
    for (const line of issue.history) {
      const [,round,text] = line.match(/^круг (\d+): (.*)$/s) || [];
      history.append(el('li','',round && el('span','','Цикл '+round),el('div','',text || line)));
    }
    body.append(el('h3','','История'),history);
  }
  card.append(body);
  return card;
}

function renderLedger() {
  const box = byId('issues');
  const expanded = new Set(Array.from(box.querySelectorAll('.finding[open]'),n => n.dataset.issue));
  const ledger = reviewIssues(run);
  if (!ledger.length) { box.replaceChildren(el('p','empty','Замечаний пока нет.')); return; }
  const publication = run.state.publication;
  const review = publication?.kind === 'gitlab.comments' || run.graph?.source === 'mr';
  const comments = new Map((publication?.comments || []).map(c => [c.id,c]));
  const waiting = publication?.kind === 'gitlab.comments' && run.state.status === 'waiting';
  const reportOnly = m => publication?.kind === 'gitlab.comments' && !comments.get(m.id)?.sent && (!waiting || !comments.has(m.id));
  const toolbar = el('div','finding-toolbar');
  const groups = el('div','finding-groups');
  const filters = el('div','finding-filters');
  const list = el('div',review ? 'findings review-list' : 'findings');
  const cards = new Map();
  const options = [['all','Все',() => true]];
  if (!review) {
    options.push(['open','Нерешённые',m => !settled(m)],['closed','Закрытые',settled]);
  } else if (publication?.kind === 'gitlab.comments') {
    if (waiting) options.push(['draft','Черновики',m => comments.has(m.id) && !comments.get(m.id).sent]);
    options.push(['sent','Отправлены',m => comments.get(m.id)?.sent],['report','Только отчёт',reportOnly]);
  }
  const matches = new Map();
  function refresh() {
    const match = matches.get(issueFilters.state);
    for (const btn of groups.children) btn.setAttribute('aria-pressed',String(btn.dataset.state === issueFilters.state));
    for (const [item,m] of cards) {
      item.hidden = !match(m) || (issueFilters.severity && m.severity !== issueFilters.severity) ||
        (issueFilters.node && m.node !== issueFilters.node);
    }
    empty.hidden = !!list.querySelector(':scope > :not([hidden])');
  }
  for (const [key,label,match] of options) {
    const count = ledger.filter(match).length;
    if (review && !count) continue;
    matches.set(key,match);
    const btn = button(label,() => { issueFilters.state = key; refresh(); },'finding-filter');
    btn.dataset.state = key;
    btn.append(el('span','',String(count)));
    groups.append(btn);
  }
  if (!matches.has(issueFilters.state)) issueFilters.state = 'all';
  function picker(key,label,values,caption) {
    const select = el('select');
    select.setAttribute('aria-label',label);
    select.add(new Option(label,''));
    for (const v of values) select.add(new Option(caption(v),v));
    select.value = issueFilters[key];
    if (select.selectedIndex === -1) { issueFilters[key] = ''; select.value = ''; }
    select.onchange = () => { issueFilters[key] = select.value; refresh(); };
    filters.append(select);
  }
  picker('severity','Все уровни',severityOrder.filter(v => ledger.some(m => m.severity === v)),v => v);
  picker('node','Все воркеры',new Set(ledger.map(m => m.node).filter(Boolean)),v => nameOf(v).replace(/^Воркер · /,''));
  toolbar.append(groups,filters);
  const ordered = review ? byLocation(ledger) : [...ledger].sort((a,b) => settled(a)-settled(b)).map(m => [m]);
  for (const group of ordered) {
    for (const issue of group) {
      const comment = comments.get(issue.id);
      const card = issueCard(issue,review,comment,group.length,reportOnly(issue));
      card.open = expanded.has(issue.id);
      list.append(card);
      cards.set(card,issue);
    }
  }
  const empty = el('p','empty','По этим фильтрам замечаний нет.');
  box.replaceChildren(toolbar,list,empty);
  refresh();
}

// Одна строка на шаг плюс отдельные ошибки внутри него. Для шагов без
// events.jsonl (проверки, решение, внешний writer) достаточно state.json.
function milestones(errors, index) {
  const rows = [];
  (run.state.steps || []).forEach((s,i) => {
    if (index && String(i) !== index) return;
    rows.push({step:i,ts:s.ended || s.started,tone:stepTone(s),text:stepText(s),duration:elapsed(s)});
  });
  for (const e of errors) {
    if (!run.state.steps?.[e.step]) continue;
    const detail = e.message || e.text || e.title || e.detail || 'Процесс завершился с ошибкой';
    rows.push({step:e.step,ts:e.ts,tone:'warning',text:'Ошибка · '+detail,detail:e.detail || detail});
  }
  return rows.sort((a,b) => Date.parse(b.ts) - Date.parse(a.ts) || b.step-a.step);
}
function eventNode(row) {
  const s = run.state.steps[row.step];
  const brief = compact(row.text,94);
  const body = el('div','event-body',el('span','event-text',brief));
  if (row.detail || brief !== row.text) {
    const details = el('details','',el('summary','','Подробности'),el('pre','code small',row.detail || row.text));
    details.dataset.key = row.step+'-'+row.ts;
    body.append(details);
  }
  const name = nameOf(s.node).replace(/^Воркер · /,'');
  const source = button(name,() => chooseStep(row.step),'event-source');
  const duration = el('span','event-duration',row.duration);
  if (row.tone === 'running') duration.dataset.timer = row.step;
  return el('article','event '+row.tone,el('time','',time(row.ts)),el('span','event-round',loopNodes.has(s.node) ? 'Цикл '+s.round : ''),
    source,body,duration);
}
function resultNode(raw) {
  const code = el('pre','code',raw || 'Файл пуст.');
  let data;
  try { data = JSON.parse(raw); } catch { return code; }
  if (!data || typeof data !== 'object') return code;
  for (const key of ['issues','items','fixes','declined','previous','blocking']) {
    if (data[key] && (!Array.isArray(data[key]) || data[key].includes(null))) return code;
  }
  const result = el('div','step-result');
  if (data.summary) result.append(el('p','',data.summary));
  for (const issue of data.issues || []) {
    const place = [issue.file,issue.line].filter(Boolean).join(':');
    result.append(el('details','issue',el('summary','',pill(issue.severity === 'blocker' ? 'error' : 'neutral',issue.severity),
      el('strong','',issue.title),el('span','muted',place)),el('p','',issue.rationale),el('p','',issue.suggested_fix)));
  }
  for (const item of data.items || []) result.append(el('p','',pill(item.ok?'ok':'error',item.ok?'Пройдено':'Ошибка'),' ',item.cmd));
  for (const item of [...(data.fixes || []),...(data.declined || []),...(data.previous || [])]) {
    result.append(el('p','',el('b','',item.id),' · ',item.what || item.reason || item.comment || item.status));
  }
  for (const key of data.blocking || []) result.append(el('p','',run.ledger?.find(m => m.id===key)?.title || key));
  result.append(el('details','context',el('summary','','Исходный JSON'),code));
  return result;
}

function selector(rows,current,placeholder,fn) {
  const select = el('select','');
  select.setAttribute('aria-label','Запуск шага');
  if (placeholder) select.add(new Option(placeholder,''));
  for (const [i,s] of rows) {
    select.add(new Option((loopNodes.has(s.node) ? 'Цикл ' + s.round + ' · ' : '') + nameOf(s.node) + ' · ' + time(s.started), String(i)));
  }
  select.value = current;
  select.onchange = () => fn(select.value);
  return select;
}
function renderWork() {
  const rows = Array.from((run.state.steps || []).entries()).reverse();
  if (!rows.some(([i]) => String(i) === selected)) selected = '';
  const controls = el('div','controls',selector(rows,selected,'Все шаги',v => {
    selected=v;
    tab=['gate','command'].includes(stageType(run.state.steps[v]?.node)) ? 'gate' : 'events';
    showView(view);
  }));
  const s = run.state.steps?.[selected];
  let tabs = ['events'];
  if (s) {
    if (['gate','command'].includes(stageType(s.node))) tabs.push('gate','result');
    else if (['triage','action'].includes(stageType(s.node)) || s.mode==='external') tabs=['result'];
    else if(stageType(s.node)==='source') tabs=['events'];
    else if (s.mode === 'interactive') tabs.push('prompt');
    else tabs.push('result','prompt','stderr');
  }
  if (!tabs.includes(tab)) tab = tabs[0];
  for (const t of tabs) {
    const btn = button(labels[t],() => {tab=t;showView(view);});
    btn.setAttribute('aria-pressed', String(t === tab));
    controls.append(btn);
  }
  const box = byId('history');
  box.replaceChildren(controls);
  if (s) box.append(el('p','context muted',stepText(s)));
  box.append(el('div','output'));
}

function renderContent() {
  if (!run) return;
  if (view === 'overview') overview();
  else if (view === 'issues') renderLedger();
  else renderWork();
  syncView();
  refreshOutput();
}

let outputRequest;
async function refreshOutput() {
  outputRequest?.abort();
  outputRequest = new AbortController();
  const {signal} = outputRequest;
  if (!run || view === 'issues') return;
  const recent = view === 'overview';
  const box = recent ? byId('recent') : byId(view).querySelector('.output');
  if (!box) return;
  const kind = recent ? 'events' : tab;
  const index = recent ? '' : selected;
  const url = kind === 'events' ? '/events?errors=1' + (index ? '&step=' + index : '') : '/steps/' + index + '/' + kind;
  try {
    const data = await json(api + url,signal);
    if (signal.aborted) return;
    const old = box.querySelector('.stream,pre.code');
    const scroll = old?.scrollTop || 0;
    const left = old?.scrollLeft || 0;
    const atEnd = !old || old.scrollHeight-scroll-old.clientHeight < 30;
    const expanded = Array.from(box.querySelectorAll('details[open]'),d => d.dataset.key || d.parentElement.textContent);
    box.replaceChildren();
    if (kind === 'events') {
      if (recent) box.append(el('div','section-title',el('h2','',roundChoice ? 'События цикла '+roundChoice : 'Последние события'),button('Весь журнал',() => {
        selected='';tab='events';showView('history');
      },'btn btn-ghost btn-mini')));
      if (data.skipped) box.append(el('p','warn','Не удалось прочитать часть журнала.'));
      if (data.truncated && !recent) box.append(el('p','muted','Показана часть ошибок. Выбери отдельный шаг для подробностей.'));
      const rows = milestones(data.events,index).filter(row => !recent || !roundChoice || (loopNodes.has(run.state.steps[row.step].node) && run.state.steps[row.step].round === roundChoice));
      if (!rows.length) box.append(el('p','empty','Событий пока нет.'));
      else box.append(el('div',recent ? '' : 'stream',...(recent ? rows.slice(0,5) : rows).map(eventNode)));
    } else {
      if (data.truncated) box.append(el('p','muted',kind === 'gate' || kind === 'stderr' ? 'Показаны последние 2 МиБ.' : 'Показаны первые 2 МиБ.'));
      box.append(kind === 'result' ? resultNode(data.text) : el('pre','code',data.text || 'Файл пуст.'));
    }
    for (const d of box.querySelectorAll('details')) d.open = expanded.includes(d.dataset.key || d.parentElement.textContent);
    const next = box.querySelector('.stream,pre.code');
    if (next && !recent) {
      next.scrollTop = atEnd && ['gate','stderr'].includes(kind) ? next.scrollHeight : scroll;
      next.scrollLeft = left;
    }
  } catch (e) {
    if (!signal.aborted) box.replaceChildren(el('p','empty',e.message));
  }
}

function terminalCommands(project) {
  const box = byId('examples');
  const projects = board?.repositories || [];
  const prefix = project ? project.command : projectCommand();
  const header = el('div','command-heading',el('h3','','В терминале'));
  if (!id && projects.length > 1) {
    const picker = el('select');
    picker.setAttribute('aria-label','Репозиторий для команд');
    const empty = new Option('Выбери репозиторий','');
    empty.disabled = true;
    picker.add(empty);
    for (const p of projects) picker.add(new Option(displayName(p.name),p.name));
    picker.value = project?.name || filter.value;
    picker.onchange = () => {
      terminalCommands(projects.find(p => p.name === picker.value));
      box.querySelector('select').focus();
    };
    header.append(picker);
  } else if (id || projects.length) {
    header.append(el('span','muted',displayName(id ? repo : projects[0].name)));
  }
  box.replaceChildren(header);
  if (!prefix) return;
  const examples = [];
  if (id) {
    examples.push(['Итоги ревью','hz report ' + id]);
    if (run && !['done','cancelled'].includes(run.state.status)) {
      if (run.state.codex_comments && run.state.publication) box.append(commandButton('$hz comments '+id,'Продолжить в исходной сессии Codex'));
      else if (run.state.publication) examples.push(['Показать черновик','hz publish ' + id]);
      else if (!run.state.pending_writer) {
        const taken = run.state.status === 'taken';
        if (taken || (run.state.status === 'waiting' && run.state.outcome === 'exhausted')) {
          examples.push(['Завершить вручную','hz finish ' + id]);
        }
        if (!taken || !run.state.external) examples.push(['Продолжить задачу','hz review ' + id]);
      }
      if (!run.state.external) examples.push(['Вернуться к writer','hz attach ' + id]);
    }
  }
  examples.push(['Новая задача','hz new "Описание задачи"']);
  if (!id) examples.push(['Задача из Jira','hz new SUP-123']);
  examples.push(['Список задач','hz']);
  for (const [label,short] of examples) {
    box.append(commandButton(short.replace(/^hz/, () => prefix),label,short));
  }
  if (prefix !== 'hz') box.append(el('details','command-prefix',el('summary','',prefix.startsWith('cd ') ? 'Путь к hz и рабочий каталог' : 'Путь к hz'),el('code','',prefix)));
}

async function openHelp() {
  const dialog = byId('help');
  if (dialog.open) return;
  terminalCommands();
  dialog.showModal();
  if (id) return;
  const box = el('section','',el('h3','','В Codex'));
  byId('codex-commands').replaceChildren(box);
  try {
    const docs = await json('/api/flows');
    for (const doc of docs) {
      if (doc.data) box.append(commandButton(codexCommand(doc.data),doc.data.title || doc.name));
    }
  } catch {
    box.append(el('p','muted','Не удалось загрузить сценарии.'));
  }
}
async function json(path,signal) {
  const res = await fetch(path,{signal});
  if (res.status === 204) throw new Error('Файл пока не появился.');
  if (!res.ok) throw new Error(res.status === 404 ? (path === api ? 'Задача не найдена' : 'Файл пока не появился.') : await res.text());
  return res.json();
}
function warn(key,text) {
  if (text) warnings.set(key,text); else warnings.delete(key);
  byId('warning').hidden = !warnings.size;
  byId('warning').textContent = [...warnings.values()].join(' · ');
}
const requests = new Map();
async function load(path,render) {
  requests.get(path)?.abort();
  const controller = new AbortController();
  requests.set(path,controller);
  try {
    const data = await json(path,controller.signal);
    if (controller.signal.aborted) return;
    render(data);
    warn(path,data.warnings?.join(' · '));
  } catch (e) {
    if (controller.signal.aborted) return;
    if (path === api) {
      run = null;
      byId('run-page').hidden = true;
    }
    byId('loading').hidden = true;
    warn(path,e.message);
  }
}

byId('commands').onclick = openHelp;
if (/Mac|iPhone|iPad/.test(navigator.platform)) byId('shortcut').textContent = '⌘ K';
document.addEventListener('keydown', e => {
  if ((e.metaKey || e.ctrlKey) && e.code === 'KeyK' && !e.altKey && !e.shiftKey) {
    e.preventDefault();
    if (byId('help').open) byId('help').close();
    else openHelp();
  }
});
byId('all').setAttribute('aria-current',id ? 'false' : 'page');
byId('search').value = history.state?.query || '';
filter.onchange = () => {
  history.replaceState(history.state,'',filter.value ? '/?repo=' + encodeURIComponent(filter.value) : '/');
  renderBoard();
};
byId('search').oninput = () => {
  history.replaceState({query:byId('search').value},'');
  renderBoard();
};
for (const b of document.querySelectorAll('[data-view]')) b.onclick = () => showView(b.dataset.view);
function refresh(change) {
  if (change.board) load('/api/runs',renderList);
  if (id && change.detail) load(api,renderRun);
  else if (id && change.feed) refreshOutput();
}
const stream = new EventSource('/api/stream' + (id ? '?' + new URLSearchParams({run:id,repo}) : ''));
stream.onmessage = e => {
  byId('connection').textContent = 'На связи';
  byId('connection').className = 'connected';
  refresh(JSON.parse(e.data));
};
stream.onerror = () => {
  byId('connection').textContent = 'Связь прервана';
  byId('connection').className = '';
};

narrowGraph.addEventListener('change',() => {
  const graph = document.querySelector('.run-graph');
  if (run && graph && view === 'overview') graph.replaceWith(roundGraph());
});
