'use strict';

function el(tag, cls, ...content) {
  const node = document.createElement(tag);
  if (cls) node.className = cls;
  node.append(...content.filter(x => x !== undefined && x !== null));
  return node;
}

const connectors = connectorRegistry.items;
const connector = id => connectors.find(c => c.id === id) || connectors[0];
const connectorChoices = role => connectors.filter(c => c[role]).map(c => [c.id,c.name]);
function flowWriter(g) {
  const nodes = Object.values(g.nodes).map(n => ({...g.presets?.[n.preset],...n}));
  const writer = nodes.find(n => n.session === 'persistent');
  const n = g.nodes[g.entries.review];
  const start = {...g.presets?.[n?.preset],...n};
  return connector(writer?.harness || (start?.kind === 'source' && start.harness));
}

function workerName(id, harness) {
  const generated = id.match(/^worker\.(codex|opencode|claude)(?:\.(\d+))?$/);
  const name = connector(harness).name;
  if (id === 'review.code' || id === 'review.astra') return name + ' · Code';
  if (id === 'review.rules') return name + ' · Rules';
  if (id === 'review.task' || id === 'review.codex') return name + ' · Task';
  const key = id.replace(/^(review|worker)\./, '');
  if (generated) return generated[2] ? name + ' ' + generated[2] : name;
  return key === harness ? name : key + ' · ' + name;
}

function chatCommand(graph) {
  return flowWriter(graph).command + ' ' + graph.graph + (graph.source === 'mr' ? ' <URL>' : '');
}

// В списке показываем короткую запись. Полная команда доступна и без Clipboard API.
function commandButton(value, label = '', short = value) {
  const code = el('code', '', short);
  const status = el('span', 'copy-state');
  status.setAttribute('role', 'status');
  let timer;
  const copy = el('button', 'copy-command');
  copy.type = 'button';
  copy.onclick = async () => {
    clearTimeout(timer);
    try {
      await navigator.clipboard.writeText(value);
      status.textContent = 'Copied';
      timer = setTimeout(() => { status.textContent = ''; }, 1600);
    } catch {
      code.textContent = value;
      window.getSelection().selectAllChildren(code);
      status.textContent = 'Text selected';
    }
  };
  copy.title = value;
  copy.setAttribute('aria-label', 'Copy ' + short + (label ? ' · ' + label : ''));
  if (label) copy.append(el('span', 'command-label', label));
  copy.append(code, status);
  return copy;
}

function svg(tag,attrs={},text){
  const n=document.createElementNS('http://www.w3.org/2000/svg',tag);
  for(const [k,v] of Object.entries(attrs))n.setAttribute(k,v);
  if(text!==undefined)n.textContent=text;
  return n;
}

// У каждого участника свой силуэт. Цвет дублирует форму и подпись.
const sprites = {
  writer: {
    body:'M9 0h2v2H9zM9 2h1v2H9zM5 3h10v2h2v2h1v6h-2v2h-3v-2H7v2H4v-2H2V7h1V5h2z',
    eyes:'M6 6h2v4H6zM12 6h2v4h-2z',
    detail:'M4 10h2v1H4zM14 10h2v1h-2z'
  },
  codex: {
    body:'M6 2h8v1h2v2h1v7h-1v2h-3v1h-2v-2H9v2H7v-1H4v-2H3V5h1V3h2zM0 7h2v5H0zM18 7h2v5h-2z',
    eyes:'M5 6h4v4H5zM11 6h4v4h-4zM9 7h2v1H9z',
    detail:'M6 7h1v1H6zM12 7h1v1h-1z'
  },
  claude: {
    body:'M6 1h2v2h4V1h2v2h2v2h2v2h2v5h-2V9h-1v4h-2v2h-2v-2H7v2H5v-2H3V9H2v3H0V7h2V5h2V3h2z',
    eyes:'M5 6h3v4H5zM12 6h3v4h-3z',
    detail:'M6 6h1v1H6zM13 6h1v1h-1z'
  },
  opencode: {
    body:'M3 2h2v1h2v2h6V3h2V2h2v5h1v5h-2v3h-3v-2H7v2H4v-3H2V7h1z',
    eyes:'M5 8h1V7h2v1h1v2H8V9H6v1H5zM11 8h1V7h2v1h1v2h-1V9h-2v1h-1z',
    detail:'M4 10h2v1H4zM14 10h2v1h-2z'
  }
};

function pixelBot(role, attrs = {}) {
  const art = sprites[role] || sprites.writer;
  const bot = svg('svg', {class:'bot bot-'+role, viewBox:'0 0 20 16', 'aria-hidden':true, ...attrs});
  bot.append(svg('path',{d:art.body,fill:'currentColor'}),
    svg('path',{d:art.eyes,class:'eyes',fill:'#101010'}),
    svg('path',{d:art.detail,fill:'#fff4e9'}));
  return bot;
}

// Рисунок надписи HZ FACTORY на сетке с шагом в один пиксель.
const wordmark = svg('svg', {class:'wordmark',viewBox:'0 0 78 9','aria-hidden':true});
wordmark.append(svg('path',{fill:'currentColor','fill-rule':'evenodd',d:[
  'M0 0h2v3h3V0h2v9H5V5H2v4H0z',
  'M8 0h7v3h-1v1h-1v1h-1v1h-1v1h4v2H8V6h1V5h1V4h1V3h1V2H8z',
  'M19 0h7v2h-5v2h4v2h-4v3h-2z',
  'M27 2h1V1h1V0h3v1h1v1h1v7h-2V6h-3v3h-2zM29 2v2h3V2z',
  'M36 1h1V0h5v2h-5v5h5v2h-5V8h-1V7h-1V2h1z',
  'M43 0h8v2h-3v7h-2V2h-3z',
  'M52 1h1V0h5v1h1v7h-1v1h-5V8h-1zM54 2v5h3V2z',
  'M60 0h6v1h1v4h-1v2h1v2h-2V7h-1V6h-2v3h-2zM62 2v2h3V2z',
  'M68 0h2v3h1v1h2V3h1V0h2v4h-1v1h-1v1h-1v3h-2V6h-1V5h-1V4h-1z'
].join(' ')}));
document.querySelector('.workspace-name').replaceChildren(pixelBot('writer'), wordmark);

const favicon = pixelBot('writer', {color:'#f43368','shape-rendering':'crispEdges'});
document.querySelector('link[rel=icon]').href = 'data:image/svg+xml,' +
  encodeURIComponent(new XMLSerializer().serializeToString(favicon));

const themeButton = document.getElementById('theme');
function theme(mode) {
  document.documentElement.dataset.theme = mode;
  const icon = svg('svg',{width:18,height:18,viewBox:'0 0 18 18','aria-hidden':true});
  const sun = 'M8 0h2v3H8zM8 15h2v3H8zM0 8h3v2H0zM15 8h3v2h-3zM3 3h2v2H3zM13 3h2v2h-2zM3 13h2v2H3zM13 13h2v2h-2zM7 5h4v2h2v4h-2v2H7v-2H5V7h2z';
  const moon = 'M6 1h4v2H8v2H7v5h2v2h5v-1h2v3h-2v2H5v-2H3v-2H2V6h2V3h2z';
  icon.append(svg('path',{fill:'currentColor',d:mode==='dark'?moon:sun}));
  themeButton.replaceChildren(icon);
  themeButton.title = mode === 'dark' ? 'Switch to light mode' : 'Switch to dark mode';
}
let initialTheme = 'light';
try { if (localStorage.getItem('hz-theme') === 'dark') initialTheme = 'dark'; } catch {}
theme(initialTheme);
themeButton.onclick = () => {
  const mode = document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark';
  theme(mode);
  try { localStorage.setItem('hz-theme',mode); } catch {}
};
