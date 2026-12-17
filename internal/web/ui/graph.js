'use strict';

// Общая геометрия редактора и снимка запуска. Обратные связи проходят
// над графом или под ним, отдельно от параллельных веток.
const nodeWidth = 184, nodeHeight = 76;
const transitions = {pass:'pass', fail:'fail', ok:'done', error:'error', continue:'revise', done:'done'};
function dest(edge) { return Array.isArray(edge.to) ? edge.to : [edge.to]; }
function mrStart(graph,id,node) {
  return graph?.source==='mr' && graph.entries?.review===id && node.kind==='source';
}

const narrowGraph = matchMedia('(max-width: 760px)');
function verticalGraph(graph) {
  const points = Object.values(graph.layout || {}).filter(Array.isArray);
  if (!points.length) return narrowGraph.matches;
  // У старого редактора раскладка шла сверху вниз.
  return Math.max(...points.map(p => p[1])) > Math.max(...points.map(p => p[0]));
}
function graphPositions(graph) {
  const vertical = verticalGraph(graph);
  const ids = Object.keys(graph.nodes);
  const seen = new Set();
  function visit(start) {
    const columns = [];
    const queue = [[start,0]];
    for (let i = 0; i < queue.length; i++) {
      const [id, rank] = queue[i];
      if (!ids.includes(id) || seen.has(id)) continue;
      seen.add(id);
      (columns[rank] ??= []).push(id);
      for (const e of graph.edges) if (e.from === id) {
        for (const to of dest(e)) queue.push([to, rank + 1]);
      }
    }
    return columns;
  }
  // Разовая подготовка может вести в середину цикла и не повторяться после writer.
  const columns = visit(graph.entries?.write);
  const prefix = visit(graph.entries?.review);
  columns.unshift(...prefix);
  const unlinked = ids.filter(id => !seen.has(id));
  if (unlinked.length) columns.push(unlinked);
  const rows = Math.max(2, ...columns.map(c => c.length));
  const pos = new Map();
  columns.forEach((column, x) => column.forEach((id, y) => {
    const row = y + (rows - column.length) / 2;
    const gap = columns.length > prefix.length && prefix.length && x >= prefix.length ? 56 : 0;
    const initial = vertical ? [32 + row*200, 20 + x*132 + gap] : [28 + x*262, 52 + row*114];
    const point = graph.layout?.[id];
    pos.set(id, Array.isArray(point) && point.length === 2 && point.every(Number.isFinite)
      ? point.map(v => Math.max(16, Math.min(v, 18000))) : initial);
  }));
  return pos;
}

function graphButton(group, label, fn) {
  group.setAttribute('role', 'button');
  group.setAttribute('aria-label', label);
  group.setAttribute('tabindex', 0);
  group.onclick = fn;
  group.onkeydown = e => {
    if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); fn(); }
  };
}

function drawGraph(canvas, graph, opts) {
  const pos = graphPositions(graph);
  if (!pos.size) {
    canvas.append(el('p','empty','Add a node to start your flow.'));
    return;
  }
  const editable = !!opts.move;
  const root = svg('svg', {class:'diagram', role:'group', 'aria-label':editable ? 'Flow graph' : 'Run graph'});
  const lines = svg('g'), nodes = new Map();
  const preview = svg('path', {class:'wire-preview'});
  root.append(lines, preview);
  canvas.append(root);
  const w = nodeWidth, h = nodeHeight;
  const vertical = verticalGraph(graph);
  const point = e => new DOMPoint(e.clientX,e.clientY).matrixTransform(root.getScreenCTM().inverse());
  if (editable) canvas.ondblclick = e => {
    if ((e.target===canvas || e.target===root) && !canvas.closest('.hand')) opts.add({point:point(e)});
  };
  const outlet = (x,y) => vertical ? [x+w/2,y+h] : [x+w,y+h/2];
  const wires = graph.edges.flatMap((edge,i) => dest(edge).map(to => ({edge,i,to})))
    .filter(({edge,to}) => pos.has(edge.from) && pos.has(to));
  function paint(moving=false) {
    const points = [...pos.values()];
    const right = Math.max(...points.map(([x]) => x + w));
    const left = Math.min(...points.map(([x]) => x));
    const bottom = Math.max(...points.map(([,y]) => y + h));
    const top = Math.min(...points.map(([,y]) => y));
    let above = top, below = bottom, west = left, east = right;
    lines.replaceChildren();
    const routes = new Set();
    for (const {edge,i,to} of wires) {
      const [x,y] = pos.get(edge.from), [tx,ty] = pos.get(to);
      const start = x+w, a = y+h/2, b = ty+h/2;
      let path, lx, ly, arrow;
      const label = [transitions[edge.when] || edge.when, edge.guard?.max && '×'+edge.guard.max].filter(Boolean).join(' ');
      // Второе условие между той же парой узлов должно оставаться доступным для выбора.
      const pair = edge.from+'>'+to;
      const bypass = opts.loop && !opts.loop.nodes.has(edge.from) && opts.loop.nodes.has(to) &&
        (vertical ? ty-y > 230 : tx-x > 400);
      const back = routes.has(pair) || bypass || (vertical ? ty < y+h+12 : tx < start+18);
      routes.add(pair);
      if (vertical && !back) {
        lx = (x+tx+w)/2; ly = (y+h+ty)/2;
        path = 'M'+(x+w/2)+' '+(y+h)+' C'+(x+w/2)+' '+ly+' '+(tx+w/2)+' '+ly+' '+(tx+w/2)+' '+(ty-2);
        arrow = 'translate('+(tx+w/2)+' '+(ty-2)+') rotate(90)';
      } else if (vertical) {
        const leftward = ['fail','error'].includes(edge.when);
        lx = leftward ? (west -= 18) : (east += 18);
        ly = (a+b)/2;
        const end = leftward ? tx-2 : tx+w+2;
        path = 'M'+(leftward ? x : x+w)+' '+a+' H'+lx+' V'+b+' H'+end;
        arrow = 'translate('+end+' '+b+') rotate('+(leftward ? 0 : 180)+')';
      } else if (back) {
        const up = ['fail','error'].includes(edge.when);
        const lane = up ? (above -= 32) : (below += 32);
        const offset = edge.from === to ? 34 : 0;
        const sx = x+w/2+offset, end = tx+w/2-offset;
        const targetY = up ? ty-2 : ty+h+2;
        path = 'M'+sx+' '+(up ? y : y+h)+' V'+lane+' H'+end+' V'+targetY;
        arrow = 'translate('+end+' '+targetY+') rotate('+(up ? 90 : -90)+')';
        lx = (sx+end)/2; ly = lane;
      } else {
        lx = (start+tx)/2; ly = (a+b)/2;
        path = 'M'+start+' '+a+' C'+lx+' '+a+' '+lx+' '+b+' '+(tx-2)+' '+b;
        arrow = 'translate('+(tx-2)+' '+b+')';
      }
      const state = opts.edgeState?.(i,to) || '';
      const line = svg('g',{class:'wire '+state+(back?' return':'')});
      const description = edge.from+' → '+to+(label?' · '+label:'');
      line.append(svg('title',{},description),svg('path',{class:'route',d:path}),
        svg('path',{class:'tip',transform:arrow,d:'M0 0l-8 -5v10z'}));
      if (editable) {
        line.append(svg('path',{class:'wire-hit',d:path}));
        graphButton(line,description,() => opts.edge(i,to));
      }
      if (label) line.append(svg('text',{transform:'translate('+lx+' '+ly+') rotate('+(vertical && back ? -90 : 0)+')',y:4,'text-anchor':'middle'},label));
      if (editable && opts.canInsert(i)) {
        const insert = svg('g',{class:'insert',transform:'translate('+(lx+(vertical?20:0))+' '+(ly-(vertical?0:20))+')'});
        insert.append(svg('rect',{x:-11,y:-11,width:22,height:22}),svg('path',{d:'M-5 0H5M0 -5V5'}));
        graphButton(insert,'Insert node · '+description,() => opts.add({edge}));
        insert.addEventListener('click',e=>e.stopPropagation());
        insert.addEventListener('keydown',e=>e.stopPropagation());
        line.append(insert);
      }
      lines.append(line);
    }
    for (const [id,g] of nodes) g.setAttribute('transform','translate('+pos.get(id).join(' ')+')');
    for (const port of root.querySelectorAll('.port')) {
      const [x,y] = pos.get(port.dataset.port);
      port.setAttribute('transform','translate('+outlet(x,y).join(' ')+')');
    }
    if (moving) return;
    const minX = Math.min(0,west-14);
    let minY = Math.min(0,above-(editable ? 38 : 22));
    if (opts.loop) {
      // Панель привязана к границам повторяемых узлов, включая обратные стрелки.
      const area = [...pos].filter(([id]) => opts.loop.nodes.has(id)).map(([,p]) => p);
      if (area.length) {
        const x = Math.min(...area.map(p => p[0]))-16;
        const end = Math.max(...area.map(p => p[0]))+w+16;
        const y = Math.min(...area.map(p => p[1])) - (vertical ? 29 : top-above+36);
        const bottomY = Math.max(...area.map(p => p[1]))+h+(vertical ? 15 : below-bottom+14);
        minY = Math.min(minY,y-30);
        const frame = svg('rect',{class:'loop-frame',x,y,width:end-x,height:bottomY-y});
        root.prepend(frame);
        const bar = svg('foreignObject',{class:'loop-controls',x,y:y-23,width:end-x,height:46});
        bar.append(opts.loop.controls);
        root.append(bar);
        // В момент отрисовки SVG ещё не вставлен в страницу.
        requestAnimationFrame(() => {
          const tabs = opts.loop.controls;
          const current = tabs.querySelector('[aria-pressed=true]');
          if (current) tabs.scrollLeft = current.offsetLeft - tabs.clientWidth/2;
        });
      }
    }
    const width = east+(vertical ? 14 : 28)-minX, height = Math.max(260,below+26-minY);
    root.setAttribute('viewBox',[minX,minY,width,height].join(' '));
    root.style.maxWidth = width+'px';
    root.style.minWidth = Math.round(width*(editable ? .71 : vertical ? .76 : .83))+'px';
  }

  // Фиксируем масштаб на время жеста, иначе при расширении холста узел уходит от курсора.
  function gesture(handle,id,wire) {
    handle.onpointerdown = e => {
      if (e.button !== 0) return;
      const [x,y] = pos.get(id);
      const scale = root.getScreenCTM().a;
      let moved = false;
      handle.setPointerCapture(e.pointerId);
      handle.onpointermove = v => {
        const dx = (v.clientX-e.clientX)/scale, dy = (v.clientY-e.clientY)/scale;
        if (!moved && Math.abs(dx)+Math.abs(dy) < 5) return;
        moved = true;
        if (wire) {
          preview.setAttribute('d','M'+outlet(x,y).join(' ')+' l'+dx+' '+dy);
        } else {
          pos.set(id,[x+dx,y+dy].map(c => Math.max(16,Math.min(18000,Math.round(c)))));
          paint(true);
        }
      };
      const finish = v => {
        handle.onpointermove = handle.onpointerup = handle.onpointercancel = null;
        preview.removeAttribute('d');
        if (!moved) return;
        // После перетаскивания браузер также присылает click.
        const prevent = event => event.stopImmediatePropagation();
        handle.addEventListener('click',prevent,{once:true,capture:true});
        setTimeout(() => handle.removeEventListener('click',prevent,true),0);
        if (v.type === 'pointercancel') { pos.set(id,[x,y]); paint(); return; }
        if (!wire) { opts.move(Object.fromEntries(pos)); return; }
        const hit = document.elementFromPoint(v.clientX,v.clientY);
        if (!hit || !canvas.contains(hit)) return;
        const target = hit.closest('[data-node],[data-port]');
        if (target) opts.connect(id,target.dataset.node || target.dataset.port);
        else opts.add({from:id,point:point(v)});
      };
      handle.onpointerup = handle.onpointercancel = finish;
    };
  }
  for (const [id] of pos) {
    const info = opts.node(id);
    const group = svg('g',{class:'graph-node '+(info.state||'')+(info.selected?' selected':''),'data-node':id});
    const offset = info.role ? 52 : 14;
    const clip = (text,n) => text.length > n ? text.slice(0,n-1)+'…' : text;
    const compact = !editable && info.role && info.name.length > 11;
    const name = compact && info.name.length > 13 ? info.name.replace(' · ', '·') : info.name;
    group.append(svg('title',{},info.hint || id),svg('rect',{class:'frame',width:w,height:h}),
      svg('text',{class:compact?'node-name compact':'node-name',x:offset,y:30},clip(name,compact?14:info.role?13:16)),
      svg('text',{class:'node-detail',x:14,y:57},clip(info.detail,20)));
    if (info.role) group.append(pixelBot(info.role,{x:11,y:12,width:32,height:26}));
    if (!editable) group.append(svg('rect',{class:'signal',x:w-20,y:14,width:8,height:8}));
    root.append(group);
    nodes.set(id,group);
    if (!info.disabled) graphButton(group,info.name+' · '+info.detail,() => opts.choose(id));
    if (!editable) continue;
    if (graph.entries.review===id) {
      const flag=svg('g',{class:'entry-flag',transform:'translate(0 -23)'});
      flag.append(svg('title',{},'Start of review'),svg('path',{d:'M0 0h4v3h4v3h3v3H8v3H4v3H0z'}),
        svg('text',{x:16,y:12},'Start'));
      group.append(flag);
    }
    const more=svg('g',{class:'node-more',transform:'translate('+(w-30)+' -25)'});
    more.append(svg('title',{},'Node actions'),svg('rect',{width:30,height:25}),
      svg('path',{d:'M6 11h4v4H6zM13 11h4v4h-4zM20 11h4v4h-4z'}));
    graphButton(more,'Node actions '+id,()=>{
      const rect=more.getBoundingClientRect();
      opts.menu(id,rect.left,rect.bottom);
    });
    for(const type of ['pointerdown','click','keydown'])more.addEventListener(type,e=>e.stopPropagation());
    group.append(more);
    group.oncontextmenu=e=>{e.preventDefault();opts.menu(id,e.clientX,e.clientY);};
    group.addEventListener('keydown',e=>{
      if(e.key==='F2'){e.preventDefault();opts.rename(id);}
      if(e.key==='Delete'){e.preventDefault();opts.remove(id);}
    });
    gesture(group,id,false);
    if (info.terminal) continue;
    const port = svg('g',{class:'port','data-port':id});
    port.append(svg('title',{},'Click to add a node or drag to connect'),svg('rect',{x:-11,y:-11,width:22,height:22}),
      svg('path',{d:'M-5 0H5M0 -5V5'}));
    graphButton(port,'Add node after '+id,() => opts.add({from:id}));
    gesture(port,id,true);
    root.append(port);
  }
  paint();
}
