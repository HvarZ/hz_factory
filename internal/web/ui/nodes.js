'use strict';

let undoGraph=null;

function rememberGraph(label){
  return {flow:structuredClone(flow),selected,selectedEdge,raw,dirty,label};
}

function deleteNode(id){
  const before=rememberGraph('Undo deletion');
  removeNode(id);
  selected=selectedEdge=null;
  changed();
  undoGraph=before;
  render();
}

function undoGraphChange(){
  if(!undoGraph)return;
  ({flow,selected,selectedEdge,dirty,raw}=undoGraph);
  undoGraph=null;
  connecting=false;
  notice('');
  render();
}

function renameNode(id){
  requestName('Node ID',id,next=>update(()=>{
    flow.nodes[next]=flow.nodes[id];
    delete flow.nodes[id];
    if(flow.layout?.[id]){
      flow.layout[next]=flow.layout[id];
      delete flow.layout[id];
    }
    for(const edge of flow.edges){
      if(edge.from===id)edge.from=next;
      edge.to=dest(edge).map(key=>key===id?next:key);
    }
    for(const key in flow.entries)if(flow.entries[key]===id)flow.entries[key]=next;
    selected=next;selectedEdge=null;connecting=false;
  }),null,'node');
}

function canInsert(edge){
  const n=resolved(flow,edge.from);
  return (n.session==='persistent'||['source','gate','command'].includes(n.kind)) &&
    dest(edge).every(id=>!['triage','action'].includes(resolved(flow,id).kind));
}

function nodeName(id){
  const n=resolved(flow,id);
  if(mrStart(flow,id,n))return connector(n.harness).name;
  if(n.session==='persistent')return 'Writer';
  return n.kind==='harness'?workerLabel(id,n.harness):kinds[n.kind];
}

function workerLabel(id,harness){
  if (['review.code','review.task','review.rules'].includes(id)) {
    return connector(harness).name;
  }
  return workerName(id,harness);
}

function terminalNode(n){
  return n.kind==='action' || (flow.source==='mr' && n.kind==='triage' && !nodes(flow,'action').length);
}

// Одно ребро в YAML может запускать всю группу. Последовательный шаг ставим перед ней.
function nodePlan({from,edge,point}){
  const group=workers(flow);
  const tri=nodes(flow,'triage')[0];
  const mr=flow.source==='mr';
  const origin=from && resolved(flow,from);
  const worker=group.includes(from);
  const outgoing=from?reach(flow,from):[];
  const next=outgoing.find(e=>!e.when || e.when==='pass' || e.when==='ok');
  const insert=edge || (next && canInsert(next) ? next : null);
  const branches=flow.edges.filter(e=>dest(e).every(id=>group.includes(id)) &&
    (edge ? e===edge : !from || (worker?dest(e).includes(from):e===next)));
  const parallel=(!point || from) && branches.length===1 ? branches[0] : null;
  const steps=[];
  const fresh=!edge && !from;
  const sequential=fresh || insert || (origin && !worker && origin.kind!=='triage' && !next);
  if(sequential)steps.push(...(mr?['source']:['gate','command','source']));
  if(!tri && (fresh || worker))steps.push('triage');
  if(!mr && !nodes(flow,'action').length && (fresh || origin?.kind==='triage') &&
      (!tri || resolved(flow,tri).mode!=='collect'))steps.push('action');
  if(!mr && !flow.entries.write && !nodes(flow,'harness').some(id=>resolved(flow,id).session==='persistent') &&
      (fresh || (origin?.kind==='triage' && origin.mode!=='collect')))steps.push('writer');
  return {from,point,tri,parallel,insert,steps,showWorkers:parallel || fresh || (!edge && sequential && !next)};
}

function nodeDefaults(kind){
  if(connectors.some(c=>c.id===kind && c.worker))return {
    kind:'harness',permissions:'read-only',mcp:'none',skills:'none',skill:'skills/hz-reviewer/SKILL.md',
    output:'schemas/verdict.json',harness:kind,prompt:'prompts/review-code.md'
  };
  if(kind==='writer')return {kind:'harness',harness:connectorRegistry.writer,session:'persistent',interactive:true,
    permissions:'workspace-write',prompt:'prompts/writer-turn.md',skill:'skills/hz-writer/SKILL.md',output:'schemas/round.json'};
  if(kind==='source' && !flow.entries.review)return {kind,harness:connectorRegistry.writer};
  if(kind==='action')return {kind,uses:'gitlab.draft'};
  if(kind==='triage' && flow.source==='mr' && !nodes(flow,'action').length){
    return {kind,mode:'collect',comments:true,blocking:['blocker','major','minor']};
  }
  if(kind==='triage')return {kind,mode:'collect'};
  return kind==='command'?{kind,run:''}:{kind};
}

function placeNode(id,point,from,split,branch) {
  if (!point && !flow.layout) return;
  const positions = graphPositions(flow);
  const vertical = verticalGraph(flow);
  const axis = vertical ? 1 : 0, step = vertical ? 132 : 262;
  let at;
  if (split) {
    at = [...positions.get(split.from)];
    const start = at[axis];
    for (const p of positions.values()) if (p[axis] > start) p[axis] += step;
    at[axis] += step;
  } else if (branch) {
    const last = dest(branch).map(key=>positions.get(key)).sort((a,b)=>b[1-axis]-a[1-axis])[0];
    at = [...last];
    at[1-axis] += vertical ? 200 : 114;
  } else {
    at = from ? [...positions.get(from)] : [28,52];
    at[axis] = (from ? at[axis] : Math.max(0,...Array.from(positions.values(),p=>p[axis])))+step;
  }
  if (point) {
    const drop = [point.x-nodeWidth/2,point.y-nodeHeight/2].map(v=>Math.max(16,Math.round(v)));
    // При добавлении в группу сохраняем её колонку, чтобы связи не шли назад.
    if (branch || split) drop[axis] = at[axis];
    at = drop;
  }
  while ([...positions.values()].some(([x,y])=>Math.abs(at[0]-x)<nodeWidth+20 && Math.abs(at[1]-y)<nodeHeight+16)) {
    at[1-axis] += vertical ? 200 : 114;
  }
  positions.set(id,at);
  flow.layout = Object.fromEntries(positions);
}

function addNode(plan,kind){
  const {from,tri,parallel,insert}=plan;
  const node=nodeDefaults(kind);
  const worker=node.kind==='harness' && node.session!=='persistent';
  const base=worker?'worker.'+node.harness:kind;
  let id=base;
  for(let i=2;Object.hasOwn(flow.nodes,id);i++)id=base+'.'+i;
  const before=rememberGraph('Undo addition');
  const split=!worker && insert;
  const branch=worker && parallel;
  placeNode(id,plan.point,from,split,branch);
  flow.nodes[id]=node;
  if(kind==='writer')flow.entries.write=id;
  if(!flow.entries.review && !['action','writer','triage'].includes(kind))flow.entries.review=id;
  if(branch){
    branch.to=[...dest(branch),id];
  }else if(split){
    const targets=dest(split);
    split.to=[id];
    const onward={from:id,to:targets};
    if(kind==='gate'||kind==='command')onward.when='pass';
    flow.edges.push(onward);
  }else if(kind==='triage' && from && parallel){
    for(const sibling of dest(parallel))addEdge(sibling,id);
  }else if(from){
    addEdge(from,id,defaultCondition(from,id));
  }
  if(worker && tri && (branch || from))addEdge(id,tri);
  selected=id;selectedEdge=null;connecting=false;
  changed();
  undoGraph=before;
  render();
  const added=$('canvas').querySelector('.graph-node.selected');
  added?.focus({preventScroll:true});
  added?.scrollIntoView({block:'nearest',inline:'nearest'});
}

function pickNode(context={}){
  const plan=nodePlan(context);
  const {from,insert,steps,parallel,showWorkers}=plan;
  const picker=$('node-picker'), search=$('node-search'), list=$('node-list');
  const close=()=>picker.close();
  $('picker-title').textContent=context.edge?'Insert node':'New node';
  const place=insert && dest(insert).length>1?'before the group':insert?'before “'+nodeName(dest(insert)[0])+'”':'';
  $('picker-context').textContent=context.edge?'After “'+nodeName(insert.from)+'”':
    from?'From “'+nodeName(from)+'”':context.point?'On the canvas without connections':flow.title||flow.graph;
  function item(group,kind,name,description,role=kind){
    const icon=sprites[role]?pixelBot(role):el('span','step-icon',{gate:'✓',command:'>_',source:'⑂',triage:'◇',action:'↗'}[kind]);
    const row=button('',()=>{close();addNode(plan,kind);},'node-choice');
    row.append(icon,el('span','',el('strong','',name),sub(description)));
    row.dataset.group=group;
    row.dataset.search=[group,name,description,kind].join(' ').toLowerCase();
    list.append(row);
  }
  list.replaceChildren();
  if(showWorkers){
    const label=parallel?'Workers · parallel':'Workers';
    for(const [id,name] of connectorChoices('worker'))item(label,id,name,'New worker');
  }
  const details={
    writer:'Apply fixes in your original chat',source:'Capture a code snapshot',
    gate:'Run checks from hz.yaml',command:'Run a command in the worktree',
    triage:from && parallel?'Collect findings from the group':'Collect worker findings',
    action:'Draft MR'
  };
  for(const kind of steps){
    const group=insert?'Insert '+place:'Steps';
    if(kind==='source' && flow.source==='mr' && !flow.entries.review){
      item(group,kind,connector(connectorRegistry.writer).name,'Fetch the MR via GitLab MCP','writer');
    }else item(group,kind,kinds[kind],details[kind]);
  }
  const rows=Array.from(list.children);
  search.value='';
  search.hidden=!rows.length;
  function filter(){
    const query=search.value.trim().toLowerCase();
    let group;
    list.replaceChildren();
    for(const row of rows){
      if(!row.dataset.search.includes(query))continue;
      if(group!==row.dataset.group){
        group=row.dataset.group;
        list.append(el('h3','',group));
      }
      list.append(row);
    }
    if(!list.children.length)list.append(hint(rows.length?'No matches':'No steps available for this output.'));
    list.scrollTop=0;
  }
  filter();
  search.oninput=filter;
  picker.onkeydown=e=>{
    const items=Array.from(list.querySelectorAll('button'));
    if(e.target===search && e.key==='Enter'){e.preventDefault();items[0]?.click();}
    if(['ArrowUp','ArrowDown'].includes(e.key) && (e.target===search||list.contains(e.target))){
      e.preventDefault();
      const next=items.indexOf(e.target)+(e.key==='ArrowDown'?1:-1);
      (items[next]||search).focus();
    }
  };
  $('picker-close').onclick=close;
  picker.show();
  if(!search.hidden)search.focus();
}

function nodeMenu(id,x,y){
  $('node-picker').close();
  const menu=$('node-menu');
  const n=resolved(flow,id);
  menu.replaceChildren(sub(id));
  function action(label,fn,key='',danger=false){
    const row=button(label,()=>{menu.hidePopover();fn();},danger?'danger':'');
    if(key)row.append(el('kbd','',key));
    menu.append(row);
  }
  action('Rename ID',()=>renameNode(id),'F2');
  if(!terminalNode(n))action('Connect',()=>{connecting=false;connect(id);});
  action('Delete node',()=>deleteNode(id),'Del',true);
  menu.showPopover();
  menu.style.left=Math.max(8,Math.min(x,innerWidth-menu.offsetWidth-10))+'px';
  menu.style.top=Math.max(8,Math.min(y,innerHeight-menu.offsetHeight-10))+'px';
  menu.querySelector('button').focus({preventScroll:true});
  menu.onkeydown=e=>{
    if(!['ArrowDown','ArrowUp'].includes(e.key))return;
    e.preventDefault();
    const items=Array.from(menu.querySelectorAll('button'));
    items[(items.indexOf(e.target)+(e.key==='ArrowDown'?1:-1)+items.length)%items.length].focus();
  };
}
