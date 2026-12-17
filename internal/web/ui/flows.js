'use strict';

const $ = id => document.getElementById(id);
const kinds = {writer:'Writer',source:'Snapshot',gate:'Checks',harness:'Worker',triage:'Decision',action:'GitLab',command:'Command'};
const levels = ['blocker','major','minor','nit'];
const profiles = {
  'Quick': [2,['blocker']],
  'Standard': [6,['blocker','major']],
  'Strict': [10,['blocker','major','minor']]
};
const outcomes = {source:['ok'],gate:['pass','fail'],command:['pass','fail'],harness:['ok','error'],triage:['continue','done'],action:[]};
const query = new URLSearchParams(location.search);
let snapshot=false;
let docs=[], flow, original, tab='Graph', selected, selectedEdge, templates={}, dirty=false, connecting=false, raw='';

function button(title,fn,style='btn') {
  const b=el('button',style,title);
  b.type='button';
  b.onclick=fn;
  return b;
}
function anchor(text,url,cls=''){
  const a=el('a',cls,text);
  a.href=url;
  return a;
}
const line=(...xs)=>el('div','line',...xs);
const actions=(...xs)=>el('div','actions',...xs);
const fields=(...xs)=>el('div','fields',...xs);
const field=(label,control)=>el('label','field',label,control);
const sheet=(...xs)=>el('section','sheet',...xs);
const hint=text=>el('p','hint',text);
const tag=(text,cls='')=>el('span','tag '+cls,text);
const sub=text=>el('span','sub',text);
const title=text=>el('h2','',text);
function input(value,set,placeholder='',type='text'){
  const n=el(type==='textarea'?'textarea':'input');
  if(type==='textarea')n.rows=4;
  else {n.type=type;if(type==='number')n.min=1;}
  n.value=value??'';
  n.placeholder=placeholder;
  n.oninput=()=>{set(type==='number'?Number(n.value):n.value);changed();};
  return n;
}
function select(options,value,fn){
  const n=el('select');
  for(const x of options)n.add(Array.isArray(x)?new Option(x[1],x[0]):new Option(x,x));
  n.value=value;
  n.onchange=()=>fn(n.value);
  return n;
}
function toggle(label,checked,fn){
  const c=el('input');c.type='checkbox';c.checked=checked;
  c.onchange=()=>fn(c.checked);
  return el('label','check',c,label);
}
function notice(text,error=false){
  $('notice').hidden=!text;
  $('notice').textContent=text;
  $('notice').className=error?'error':'';
  if(text)$('notice').scrollIntoView({block:'nearest'});
}
function changed(){
  undoGraph=null;
  $('undo-graph')?.remove();
  if(tab!=='YAML')raw='';
  dirty=true;notice('');
  if($('save'))$('save').disabled=false;
}
function update(fn){fn();raw='';changed();render();}
function resolved(g,id){
  const n=g.nodes[id];
  return {...g.presets?.[n?.preset],...n};
}
function nodes(g,kind){
  return Object.keys(g.nodes).filter(id=>resolved(g,id).kind===kind);
}
function workers(g){return nodes(g,'harness').filter(id=>resolved(g,id).session!=='persistent');}
function reach(g,from){return g.edges.filter(e=>e.from===from);}
function addEdge(from,to,when='',max=0){
  const e={from,to:[to]};
  if(when)e.when=when;
  if(max)e.guard={max};
  flow.edges.push(e);
}
function removeNode(id){
  delete flow.nodes[id];
  if(flow.layout)delete flow.layout[id];
  for(const e of flow.edges)e.to=dest(e).filter(x=>x!==id);
  flow.edges=flow.edges.filter(e=>e.from!==id&&dest(e).length);
  for(const key in flow.entries)if(flow.entries[key]===id)delete flow.entries[key];
  connecting=false;
}
function requestName(label,value,done,templates,scope='flow'){
  const isFlow=scope==='flow';
  const form=$('modal').querySelector('form');
  const key=el('input');key.value=value;key.required=true;
  key.pattern=isFlow?'[a-z0-9][a-z0-9_\\-]{0,63}':'[a-z0-9][a-z0-9_.\\-]*';
  const opts=templates?select(templates,templates[0][0],()=>{}):null;
  const yes=el('button','btn btn-primary',isFlow?'Create':'Rename');
  form.replaceChildren(title(label),field('ID',key));
  if(opts)form.append(field('Based on',opts));
  form.append(actions(yes,button('Cancel',()=>$('modal').close())));
  key.oninput=()=>key.setCustomValidity('');
  form.onsubmit=e=>{
    e.preventDefault();
    if(!isFlow && key.value===value){$('modal').close();return;}
    if(isFlow?docs.some(d=>d.name===key.value):Object.hasOwn(flow.nodes,key.value)||key.value==='start'){
      key.setCustomValidity('This name is already in use');key.reportValidity();return;
    }
    $('modal').close();
    done(key.value,opts?.value);
  };
  $('modal').showModal();key.select();
}
async function api(mode,body){
  const res=await fetch('/api/flows'+(mode?'/'+mode:''),body?{
    method:'POST',headers:{'Content-Type':'application/json','X-Hz-Editor':'1'},body:JSON.stringify(body)
  }:{});
  if(!res.ok)throw Error(await res.text());
  return res.json();
}
function payload(){return raw?{yaml:raw}:{data:flow};}
async function sync(mode){
  const revision=original?.revision||'';
  const data=tab==='YAML'?{yaml:$('yaml').value}:payload();
  const result=await api(mode,{...data,revision});
  if(mode==='format'){raw=result.yaml;return;}
  if(original && result.name!==original.name)throw Error('Duplicate the flow to change its ID.');
  if(mode==='check' && tab!=='YAML')return;
  flow=result.data;
  if(data.yaml)raw=data.yaml;
  if(mode==='save'){
    undoGraph=null;original=result;
    docs=docs.filter(d=>d.name!==result.name).concat(result);
    raw=result.yaml;dirty=false;
    history.replaceState(null,'',location.pathname+'?name='+encodeURIComponent(result.name));
    render();
  }
}
async function save(){
  try{
    if(tab==='YAML'||original)await sync('check');
    await sync('save');
    notice('Flow saved. New tasks will use this version.');
  }catch(e){notice(e.message,true);}
}
async function switchTab(next){
  if(next===tab)return;
  try{
    if(tab==='YAML')await sync('check');
    if(next==='YAML'&&!raw)await sync('format');
    tab=next;connecting=false;selectedEdge=null;render();
  }catch(e){notice(e.message,true);}
}
function create(source){
  const choices=source?[[source.name,source.data.title||source.name]]:docs.filter(d=>d.data).map(d=>[d.name,d.data.title||d.name]);
  if(!source)choices.push([':local','Blank graph · local changes'],[':mr','Blank graph · GitLab MR']);
  requestName('New flow',source?source.name+'-copy':'my-review',(id,base)=>{
    const blank=base.startsWith(':');
    flow=blank?{version:1,source:base.slice(1),entries:{},nodes:{},edges:[]}:structuredClone(source?.data||docs.find(d=>d.name===base).data);
    flow.graph=id;flow.title=source?(flow.title||base)+' · Copy':id;
    undoGraph=null;snapshot=false;notice('');original=null;raw='';dirty=true;selected='';tab='Graph';selectedEdge=null;connecting=false;
    history.replaceState(null,'','/flows?new='+id);
    render();
  },choices,'flow');
}
const workerContext = 'prompts/review-custom.md';
const prompts = [['prompts/review-task.md','Requirements'],['prompts/review-code.md','Code quality'],['prompts/review-rules.md','Rules and simplicity'],[workerContext,'Custom prompt']];
function assignment(n){
  return prompts.find(([path])=>path===n.prompt)?.[1] || n.prompt;
}
function catalog(){
  $('heading').replaceChildren(el('h1','','Flows'),button('New flow',()=>create(),'btn btn-primary'));
  const headers=['Name','Mode','Prompts','Chat command'];
  const list=el('div','catalog',el('div','catalog-header',...headers.map(sub)));
  for(const d of docs){
    if(d.error){list.append(sheet(title(d.name),hint(d.error)));continue;}
    const g=d.data;
    const url='/flows?name='+encodeURIComponent(d.name);
    const tri=resolved(g,nodes(g,'triage')[0]);
    const rounds=tri.max_rounds||6;
    const mode=tri.mode==='collect'?'Single pass':rounds===1?'One cycle':'Up to '+rounds+' cycles';
    const source=(d.builtin?'Template':'Local')+' · '+(g.source==='mr'?'GitLab MR':'Local changes');
    const links=el('div','prompt-links');
    for(const id of workers(g)){
      const n=resolved(g,id);
      const link=anchor(assignment(n),url+'&node='+encodeURIComponent(id),'prompt-link');
      const name=workerLabel(id,n.harness);
      link.prepend(pixelBot(n.harness),el('span','',name));
      link.title=name+' · '+n.prompt;
      if(n.prompt_text!=null)link.append(el('span','prompt-mark','Edited'));
      links.append(link);
    }
    list.append(el('article','catalog-row',
      el('div','',anchor(g.title||d.name,url,'catalog-link'),sub(source)),
      el('span','',mode),links,commandButton(chatCommand(g),flowWriter(g).name)));
  }
  $('content').replaceChildren(list);
}
function render(){
  if(!flow){catalog();return;}
  $('crumb-run').textContent='/  '+flow.graph;
  const saveBtn=button('Save',save,'btn btn-primary');saveBtn.id='save';saveBtn.disabled=!dirty;
  $('node-picker').close();
  $('node-menu').hidePopover();
  const previous=$('inspector');
  const oldCanvas=$('canvas');
  const scroll=oldCanvas?.querySelector('.diagram') ? [oldCanvas.scrollLeft,oldCanvas.scrollTop] : null;
  const box=$('content');box.replaceChildren();
  const heading = tab==='YAML' ? el('h1','',flow.title||flow.graph) : input(flow.title,v=>edit(flow,'title',v),flow.graph);
  heading.className='flow-title';
  heading.setAttribute('aria-label','Flow name');
  $('heading').replaceChildren(heading,
    actions(button(tab==='YAML'?'Back to graph':'YAML',()=>switchTab(tab==='YAML'?'Graph':'YAML'),'btn btn-ghost'),
    button('Duplicate',async()=>{
      try{if(tab==='YAML')await sync('check');create({name:flow.graph,data:flow});}catch(e){notice(e.message,true);}
    },'btn btn-ghost'),button('Validate',async()=>{
      try{await sync('check');notice('Flow is valid.');}catch(e){notice(e.message,true);}
    }),snapshot ? (original ? anchor('Current version','/flows?name='+encodeURIComponent(flow.graph),'btn') : null) : saveBtn));
  if(tab==='YAML'){
    const area=input(raw,v=>{raw=v;},'','textarea');
    area.id='yaml';area.spellcheck=false;area.setAttribute('aria-label','Flow YAML');
    box.append(hint('Validate the YAML to return to the graph. Editing fields reformats the YAML and removes comments.'),area);
  } else {
    editor(box);
    const pane=$('inspector');
    if(previous && previous.dataset.key===pane?.dataset.key)pane.scrollTop=previous.scrollTop;
    if(scroll)$('canvas').scrollTo(...scroll);
    if(pane && pane.dataset.key!==previous?.dataset.key){
      $('canvas').querySelector('.selected')?.scrollIntoView({block:'nearest',inline:'nearest'});
    }
  }
}
function edit(obj,key,v){
  raw='';
  if(v==='')delete obj[key];else obj[key]=v;
  changed();
}
function setting(label,obj,key,options,fallback=''){
  return field(label,select(options,obj[key]??fallback,v=>{edit(obj,key,v);render();}));
}
function stringField(label,obj,key,placeholder='',type='text'){
  return field(label,input(obj[key],v=>edit(obj,key,v),placeholder,type));
}
function workerSettings(id){
  const n=flow.nodes[id], actual=resolved(flow,id);
  const config=el('div','worker-settings');
  const models=select(connectorChoices('worker'),actual.harness,v=>{edit(n,'harness',v);delete n.model;delete n.reasoning;render();});
  const options = templates[actual.prompt] ? prompts : [...prompts,[actual.prompt,actual.prompt]];
  const builtin=actual.prompt!==workerContext && Object.hasOwn(templates,actual.prompt);
  const base=builtin ? templates[actual.prompt].trim() : '';
  function resetText(){
    if(flow.presets?.[n.preset]?.prompt_text!=null)n.prompt_text=null;
    else delete n.prompt_text;
  }
  const choice=select(options,actual.prompt,path=>{
    if(path===actual.prompt)return;
    if(resolved(flow,id).prompt_text!=null && !confirm('Replace your edited prompt with the new template?')){
      choice.value=actual.prompt;
      return;
    }
    resetText();
    edit(n,'prompt',path);
    render();
    $('prompt-choice').focus({preventScroll:true});
  });
  choice.id='prompt-choice';
  config.append(fields(field('Connector',models),stringField('Timeout',n,'timeout',actual.timeout||'30m')),
    stringField('Model',n,'model',actual.model||'Default'),
    setting('Reasoning effort',n,'reasoning',[['','Default'],...connector(actual.harness).efforts],actual.reasoning),
    field('Prompt',choice));
  if (actual.harness==='opencode') config.append(hint('For a reasoning effort, enter the model as provider/model without a variant.'));
  const editor=el('div','prompt-editor');
  const label=el('label','','Prompt text');
  label.htmlFor='prompt-'+id;
  const origin=sub('');
  const reset=button('Restore default',()=>{
    if(!confirm('Restore the original prompt? Additional instructions will stay in place.'))return;
    resetText();
    area.value=base;syncOrigin();changed();area.focus();
  },'btn btn-mini btn-ghost');
  const area=input(builtin ? actual.prompt_text??base : actual.instructions,v=>{
    if(!builtin){edit(n,'instructions',v);return;}
    if(v===base)resetText();
    else n.prompt_text=v;
    syncOrigin();
  },'What should this worker check?','textarea');
  area.id=label.htmlFor;
  area.rows=12;
  function syncOrigin(){
    reset.disabled=area.value===base;
    origin.textContent=reset.disabled?actual.prompt:'Edited in this flow · '+actual.prompt;
  }
  if(builtin)syncOrigin();
  editor.append(line(actions(label,builtin?origin:null),builtin?reset:null),area);
  config.append(editor);
  if(builtin){
    const extra=el('details','prompt-source',el('summary','','Additional instructions'),
      stringField('What else should this worker check?',n,'instructions','Instructions for this flow','textarea'));
    extra.open=!!actual.instructions;
    config.append(extra);
  }
  if(templates[actual.prompt])config.append(el('details','prompt-source',el('summary','','What hz adds to the prompt'),sub(workerContext),el('pre','code',templates[workerContext])));
  config.append(sub('Fresh session · separate worktree · read-only · no MCP'));
  return config;
}
function triageSettings(id){
  const n=flow.nodes[id], actual=resolved(flow,id);
  const box=el('div','rules');
  const collect=actual.mode==='collect';
  const checked=actual.blocking?.length?actual.blocking:['blocker','major'];
  if(collect && !actual.comments && !nodes(flow,'action').some(key=>resolved(flow,key).uses==='gitlab.comments')){
    return sub('Single pass. The report includes all findings.');
  }
  if(!collect){
    const current=()=>Object.keys(profiles).find(key=>{
      const [rounds,items]=profiles[key];
      return rounds===(resolved(flow,id).max_rounds||6)&&items.length===checked.length&&items.every(level=>checked.includes(level));
    });
    const profile=select([['','Custom'],...Object.keys(profiles)],current()||'',v=>{
      if(!v)return;
      edit(n,'max_rounds',profiles[v][0]);edit(n,'blocking',[...profiles[v][1]]);render();
    });
    const limit=stringField('Max cycles',n,'max_rounds',actual.max_rounds||'6','number');
    limit.addEventListener('input',()=>{profile.value=current()||'';});
    box.append(fields(field('Profile',profile),limit));
  }
  const choices=el('div','levels');
  box.append(el('div','',collect?'Include in draft comments':'Return to the writer',choices));
  for(const level of levels)choices.append(toggle(level,checked.includes(level),on=>{
    if(!on&&checked.length===1){render();notice('Select at least one severity.',true);return;}
    edit(n,'blocking',on?[...checked,level]:checked.filter(x=>x!==level));render();
  }));
  const report=levels.filter(level=>!checked.includes(level));
  box.append(sub(report.length?'Report only — '+report.join(', ')+'.':collect?'All findings go into the draft.':'Every finding requires a fix.'));
  return box;
}

function clearSelection(){
  $('node-picker').close();
  selected=selectedEdge=null;connecting=false;
  $('inspector')?.remove();
  $('canvas').classList.remove('linking');
  $('canvas').querySelector('.selected')?.classList.remove('selected');
  document.querySelector('.link-hint')?.remove();
}

function graphTool(label,path,fn){
  const icon=svg('svg',{viewBox:'0 0 20 20',width:20,height:20,'aria-hidden':true});
  icon.append(svg('path',{d:path,fill:'currentColor','fill-rule':'evenodd'}));
  const tool=button('',fn,'graph-tool');
  tool.title=label;
  tool.setAttribute('aria-label',label);
  tool.append(icon);
  return tool;
}

// Оставляем место для прокрутки в обе стороны. Начало координат не сдвигается при изменении окна.
const panMarginX=Math.round(innerWidth*.35), panMarginY=Math.round(innerHeight*.35);
function enablePan(canvas,plane,tools){
  const hand=graphTool('Pan canvas',
    'M5 10V4h1V3h2V1h3v1h1v1h2v1h1v2h3v1h1v8h-1v2h-1v2H8v-2H6v-2H4v-2H2v-2H1V8h3v2zM7 12H5v-1H4v-1H3v1h1v1h1v1h1v1h1v1h1v1h1v1h7v-2h1V8h-1v4h-2V5h-1v6h-2V3h-1v8H8V5H7z',
    ()=>setHand(!canvas.classList.contains('hand')));
  function setHand(active){
    canvas.classList.toggle('hand',active);
    hand.setAttribute('aria-pressed',String(active));
  }
  setHand(false);
  tools.append(hand);
  // Прокручиваем только область просмотра. Координаты узлов остаются в графе.
  plane.style.padding=panMarginY+'px '+panMarginX+'px';
  canvas.scrollTo(panMarginX,panMarginY);
  let moved=false;
  canvas.onclick=e=>{
    if(e.target===plane && !moved && !canvas.classList.contains('hand'))clearSelection();
  };
  canvas.addEventListener('pointerdown',e=>{
    if(!e.isPrimary || e.button!==0)return;
    if(!canvas.classList.contains('hand') && e.target.closest('[role=button]'))return;
    e.stopPropagation();
    const left=canvas.scrollLeft,top=canvas.scrollTop;
    plane.setPointerCapture(e.pointerId);
    canvas.classList.add('grabbing');
    moved=false;
    canvas.onpointermove=v=>{
      if(v.pointerId!==e.pointerId)return;
      const dx=v.clientX-e.clientX,dy=v.clientY-e.clientY;
      if(!moved && Math.abs(dx)+Math.abs(dy)<5)return;
      moved=true;
      canvas.scrollTo(left-dx,top-dy);
    };
    canvas.onlostpointercapture=v=>{
      if(v.pointerId!==e.pointerId)return;
      canvas.onpointermove=canvas.onlostpointercapture=null;
      canvas.classList.remove('grabbing');
    };
  },true);
}

function editor(box) {
  const ids = Object.keys(flow.nodes);
  if (!ids.includes(selected)) selected=null;
  const canvas=el('div','graph-panel'+(connecting?' linking':''));
  canvas.id='canvas';
  const tools=el('div','graph-tools');
  if(ids.length){
    tools.append(graphTool('Add node','M9 2h2v7h7v2h-7v7H9v-7H2V9h7z',()=>pickNode()));
  }
  if(undoGraph){
    const undo=graphTool(undoGraph.label,'M1 7l6-6v5h5a7 7 0 0 1 0 14v-2a5 5 0 0 0 0-10H7v5z',undoGraphChange);
    undo.id='undo-graph';
    tools.append(undo);
  }
  const board=el('div','graph-board',canvas,tools);
  box.append(board);
  if (!ids.length) {
    canvas.append(button('＋ Add first node',()=>pickNode(),'empty-add'));
    return;
  }
  const plane=el('div','graph-plane');
  canvas.append(plane);
  if(connecting)board.append(el('div','link-hint','Select a node to connect',button('×',clearSelection,'btn btn-ghost')));
  const options = {
    node(id) {
      const n = resolved(flow,id);
      const writer = n.session === 'persistent';
      const start = mrStart(flow,id,n);
      const role = writer || start ? 'writer' : n.harness;
      const name = nodeName(id);
      let detail = id;
      if (n.kind === 'harness' && !writer) {
        detail = assignment(n) || id;
      }
      if (start) detail = 'Fetch MR';
      if (n.kind === 'triage') detail = n.comments ? 'Return to chat' : n.mode === 'collect' ? 'Collect findings' : 'Cycle limit · '+(n.max_rounds || 6);
      if (n.kind === 'action') detail = n.uses === 'gitlab.draft' ? 'Draft MR' : 'MR comments';
      if (n.kind === 'gate') detail = n.timeout || '10m';
      if (writer) detail = connector(n.harness).name;
      return {name,detail,role,hint:id+' · '+detail,terminal:terminalNode(n),selected:!selectedEdge && id === selected};
    },
    choose(id) {
      if (connecting) { connect(selected,id); return; }
      selected = id; selectedEdge = null; render();
      $('canvas').querySelector('.graph-node.selected')?.focus({preventScroll:true});
    },
    move(layout) { flow.layout = layout; changed(); render(); },
    connect,
    add:pickNode,
    menu:nodeMenu,
    rename:renameNode,
    remove:deleteNode,
    canInsert:i=>canInsert(flow.edges[i]),
    edge(i,to) { selectedEdge = {i,to}; connecting = false; render(); },
    edgeState(i,to) { return selectedEdge?.i === i && selectedEdge.to === to ? 'selected' : ''; }
  };
  function refreshCanvas() {
    const scroll = [canvas.scrollLeft,canvas.scrollTop];
    plane.replaceChildren();
    drawGraph(plane,flow,options);
    canvas.scrollTo(...scroll);
  }
  refreshCanvas();
  enablePan(canvas,plane,tools);
  if (connecting || (!selectedEdge && !selected)) return;
  const pane=sheet();pane.id='inspector';
  pane.dataset.key=selectedEdge?'edge:'+selectedEdge.i+':'+selectedEdge.to:'node:'+selected;
  const close=button('×',clearSelection,'btn btn-ghost panel-close');
  close.setAttribute('aria-label','Close settings');
  const name=selectedEdge?'Connection':nodeName(selected);
  const desc=selectedEdge?flow.edges[selectedEdge.i].from+' → '+selectedEdge.to:selected;
  pane.append(line(el('div','panel-title',title(name),sub(desc)),close));
  box.append(pane);
  if (selectedEdge) { edgePanel(pane,refreshCanvas); return; }
  pane.addEventListener('input',e => { if (e.target.tagName === 'INPUT') refreshCanvas(); });
  const id = selected, n = flow.nodes[id], actual = resolved(flow,id);
  if (actual.session==='persistent' || (actual.kind==='source' && flow.entries.review===id && !nodes(flow,'harness').some(key=>resolved(flow,key).session==='persistent'))) {
    pane.append(setting('Writer',n,'harness',connectorChoices('writer'),actual.harness || 'codex'));
  }
  if (actual.kind === 'harness') {
    if (actual.session === 'persistent') pane.append(hint('The writer fixes issues in your original chat.'));
    else pane.append(workerSettings(id));
  }
  if (actual.kind === 'triage' && flow.source==='mr') {
    if(!nodes(flow,'action').length){
      pane.append(toggle('Draft comments',actual.comments===true,on=>update(()=>{n.comments=on;})));
      if(actual.comments)pane.append(hint('The writer will draft comments in your original chat, follow your instructions and wait for approval.'));
    }
    pane.append(triageSettings(id));
  } else if (actual.kind === 'triage') {
    const mode = setting('Mode',n,'mode',[['fix','Fix issues'],['collect','Collect findings']],actual.mode || 'fix');
    pane.append(el('div','decision-settings',mode,triageSettings(id)));
  }
  if (mrStart(flow,id,actual)) pane.append(hint('The writer fetches the MR via GitLab MCP. Each worker reviews a separate copy of the same commit.'));
  else if (actual.kind === 'source') pane.append(hint(flow.source === 'mr' ? 'Snapshot of the GitLab MR.' : 'Snapshot of your changes.'));
  if (actual.kind === 'action') pane.append(hint(actual.uses === 'gitlab.draft'
    ? 'Confirm in the terminal to create the draft MR.'
    : 'Your writer drafts comments using your instructions. You can review them before posting.'));
  if (actual.kind === 'gate') pane.append(hint('Run the checks defined in the project’s hz.yaml.'));
  if (actual.kind === 'command') pane.append(stringField('Worktree command',n,'run','make test','textarea'));
  if (['gate','command'].includes(actual.kind)) pane.append(stringField('Timeout',n,'timeout',actual.timeout || '10m'));
}

// В YAML параллельные ветки хранятся в одном to. Меняем только выбранную
// стрелку, сохраняя соседние цели, условие и ограничитель их перехода.
function detach(i,to) {
  const edge = flow.edges[i];
  edge.to = dest(edge).filter(id => id !== to);
  if (!edge.to.length) flow.edges.splice(i,1);
}
function putEdge(from,to,when,max,previous) {
  if (from === to) { notice('Select a different node.',true); return false; }
  if (flow.edges.some((e,i) => e.from === from && (e.when || '') === when && dest(e).includes(to)
      && !(previous?.i === i && previous.to === to))) {
    notice('These nodes are already connected.',true); return false;
  }
  if (previous) {
    const original = flow.edges[previous.i];
    // Не меняем порядок веток, когда меняется только лимит одиночного перехода.
    if (original.from === from && previous.to === to && (original.when || '') === when &&
        dest(original).length === 1 && !reach(flow,from).some(e => e !== original && (e.when || '') === when && (e.guard?.max || 0) === max)) {
      if (max) original.guard = {max}; else delete original.guard;
      changed(); return true;
    }
    detach(previous.i,previous.to);
  }
  const match = reach(flow,from).find(e => (e.when || '') === when && (e.guard?.max || 0) === max);
  if (match) match.to = [...dest(match),to];
  else addEdge(from,to,when,max);
  selectedEdge = {i:match ? flow.edges.indexOf(match) : flow.edges.length-1,to};
  connecting = false;
  changed();
  return true;
}
function conditions(from) {
  return [['','On success'],...outcomes[resolved(flow,from).kind].map(k => [k,transitions[k]+' · '+k])];
}
function defaultCondition(from,to) {
  const n = resolved(flow,from), target = resolved(flow,to);
  if (n.kind === 'triage') return target.kind === 'action' ? 'done' : 'continue';
  if (n.kind === 'gate' || n.kind === 'command') return target.session === 'persistent' ? 'fail' : 'pass';
  return '';
}
function connect(from,to) {
  if (!to) {
    selected = from; selectedEdge = null; connecting = !connecting; render(); return;
  }
  if (to === from) { notice('Select a different node.',true); return; }
  const form = $('modal').querySelector('form');
  const when = select(conditions(from),defaultCondition(from,to),() => {});
  const limit = el('input'); limit.type='number'; limit.min=1; limit.placeholder='Unlimited';
  const error = el('span','edge-error');
  form.replaceChildren(title(from+' → '+to),field('Condition',when),field('Max transitions',limit),error,
    actions(el('button','btn btn-primary','Connect'),button('Cancel',() => $('modal').close())));
  form.onsubmit = e => {
    e.preventDefault();
    if (!putEdge(from,to,when.value,Number(limit.value))) {
      error.textContent = $('notice').textContent; notice(''); return;
    }
    $('modal').close(); render();
  };
  $('modal').showModal();
}
function edgePanel(pane,refreshCanvas) {
  const {i,to} = selectedEdge, edge = flow.edges[i];
  const ids = Object.keys(flow.nodes);
  const from = select(ids.filter(id => id !== to && !terminalNode(resolved(flow,id))),edge.from,() => apply(true));
  const target = select(ids.filter(id => id !== edge.from),to,() => apply(true));
  const when = select(conditions(edge.from),edge.when || '',() => apply(false));
  const max = el('input'); max.type='number'; max.min=1; max.placeholder='Unlimited'; max.value=edge.guard?.max || '';
  function apply(redirect) {
    const condition = redirect ? defaultCondition(from.value,target.value) : when.value;
    putEdge(from.value,target.value,condition,Number(max.value),selectedEdge);
    render();
  }
  max.oninput = () => {
    if (!max.validity.valid) {max.reportValidity(); return;}
    // Не теряем клик «Сохранить» при выходе из поля.
    if (putEdge(from.value,target.value,when.value,Number(max.value),selectedEdge)) {
      refreshCanvas();
    }
  };
  pane.append(fields(field('From',from),field('To',target),field('Condition',when),field('Max transitions',max)),
    actions(button('Delete connection',() => update(() => {
      detach(selectedEdge.i,selectedEdge.to); selectedEdge=null; selected=null;
    }),'btn btn-mini btn-danger')));
}
window.addEventListener('beforeunload',e=>{if(dirty){e.preventDefault();e.returnValue='';}});
async function start(){
  [docs,templates]=await Promise.all([api(''),api('prompts')]);
  original=docs.find(d=>d.name===query.get('name'));
  if(query.has('run')){
    const project = query.get('repo');
    const path = project ? '/repos/'+encodeURIComponent(project) : '';
    const result = await fetch('/api'+path+'/runs/'+encodeURIComponent(query.get('run')));
    if(!result.ok)throw Error('Could not open the flow for this task.');
    const {state,graph} = await result.json();
    if(!graph || !state.flow_yaml || graph.graph !== query.get('name'))throw Error('Flow snapshot unavailable.');
    if(state.flow_yaml !== original?.yaml){
      snapshot=true;
      flow=graph;
      raw=state.flow_yaml;
      notice('This is the flow used for this run. Duplicate it to save changes.');
    }
  }
  if(!snapshot && original?.data){
    flow=structuredClone(original.data);raw=original.yaml;
    selected=query.get('node');
  }
  render();
}
start().catch(e=>notice(e.message,true));

narrowGraph.addEventListener('change',() => { if ($('canvas') && !flow.layout) render(); });
document.addEventListener('pointerdown',e=>{
  const picker=$('node-picker');
  if(picker.open && !$('studio').contains(e.target))picker.close();
});
document.addEventListener('keydown',e=>{
  if(!$('canvas') || $('modal').open || $('node-menu').matches(':popover-open'))return;
  if(e.key==='Escape'){
    if($('node-picker').open)$('node-picker').close();
    else if($('canvas').classList.contains('hand'))document.querySelector('.graph-tool[aria-pressed]').click();
    else if(connecting || selected || selectedEdge)clearSelection();
  }
});
