// hz mockup: экраны и поведение. Классический скрипт, не модуль.
// Модель: терминал — разговор, веб — состояние. На страницах нет поля ввода,
// только кнопки для решений рядом с состоянием.
(function () {
  'use strict';
  var D = window.HZ;

  // ===== словари =====
  var STATUS = {
    writing: { label: 'пишет', cls: 'running' },
    review: { label: 'на ревью', cls: 'running' },
    waiting: { label: 'ждёт', cls: 'waiting' },
    done: { label: 'готово', cls: 'ok' },
    taken: { label: 'у тебя', cls: 'waiting' },
    cancelled: { label: 'отменена', cls: 'neutral' }
  };
  var REASON = { question: 'ждёт ответа', decision: 'ждёт решения', error: 'ждёт решения: ошибка', stopped: 'остановлена' };
  var FROM = { writer: 'writer', triage: 'триаж', system: 'система' };
  var ISSUE = {
    open: ['открыто', 'open'], fixed: ['исправлено, ждёт проверки', 'fixed'], declined: ['отклонено, ждёт проверки', 'fixed'],
    confirmed: ['исправлено', 'ok'], accepted: ['объяснение принято', 'ok'], disputed: ['спорит', 'waiting'],
    escalated: ['нужно решение', 'escalated']
  };
  var KIND_ISSUE = { bug: 'баг', unasked: 'сверх задачи', convention: 'соглашение' };
  var HIST = {
    open: 'открыто', fixed: 'исправлено', declined: 'отклонено', confirmed: 'подтверждено',
    accepted: 'объяснение принято', disputed: 'спорит', escalated: 'нужно решение'
  };
  var PREV = {
    fixed: ['исправлено', 'ok'], still_open: ['снова открыто', 'open'],
    explanation_accepted: ['объяснение принято', 'ok'], still_disputed: ['спорит', 'waiting']
  };
  var OUTCOME = { converged: ['сошлось', 'ok'], exhausted: ['круги кончились', 'open'], escalated: ['спор по блокеру', 'escalated'] };
  var NODE_KIND = { harness: 'харнес', command: 'команда', triage: 'триаж', action: 'действие' };
  var TABS = [['feed', 'Лента'], ['prompt', 'Промпт'], ['result', 'Результат'], ['raw', 'Лог']];

  // ===== утилиты =====
  function pad(n) { return (n < 10 ? '0' : '') + n; }

  function append(el) {
    for (var i = 1; i < arguments.length; i++) {
      var c = arguments[i];
      if (c == null || c === false) continue;
      if (Array.isArray(c)) { c.forEach(function (x) { append(el, x); }); continue; }
      el.appendChild(typeof c === 'string' || typeof c === 'number' ? document.createTextNode(String(c)) : c);
    }
  }

  function h(tag, attrs) {
    var el = document.createElement(tag);
    if (attrs) Object.keys(attrs).forEach(function (k) {
      var v = attrs[k];
      if (v == null || v === false) return;
      if (k === 'class') el.className = v;
      else if (k.slice(0, 2) === 'on') el.addEventListener(k.slice(2), v);
      else el.setAttribute(k, v);
    });
    for (var i = 2; i < arguments.length; i++) append(el, arguments[i]);
    return el;
  }

  function fmtInt(n) { return String(Math.round(n)).replace(/\B(?=(\d{3})+(?!\d))/g, '\u2009'); }
  function fmtDur(sec) {
    sec = Math.max(0, Math.floor(sec));
    var hh = Math.floor(sec / 3600), m = Math.floor(sec / 60) % 60, s = sec % 60;
    return (hh ? hh + ':' + pad(m) : m) + ':' + pad(s);
  }
  function fmtDurMs(ms) { return ms == null ? '' : ms < 1000 ? '< 1 с' : fmtDur(ms / 1000); }
  function fmtMs(ms) { return ms == null ? '' : ms < 1000 ? ms + ' мс' : (ms / 1000).toFixed(1).replace('.', ',') + ' с'; }
  function fmtTokens(t) {
    var all = t.input + t.output;
    return all >= 1e6 ? (all / 1e6).toFixed(1).replace('.', ',') + '\u00a0млн' : fmtInt(all);
  }
  function plural(n, one, few, many) {
    var m10 = n % 10, m100 = n % 100;
    if (m10 === 1 && m100 !== 11) return one;
    if (m10 >= 2 && m10 <= 4 && (m100 < 12 || m100 > 14)) return few;
    return many;
  }
  function params() {
    var o = {};
    new URLSearchParams(location.search).forEach(function (v, k) { o[k] = v; });
    return o;
  }
  function toast(text) {
    var t = document.getElementById('toast');
    if (!t) t = document.body.appendChild(h('div', { id: 'toast', class: 'toast' }));
    t.textContent = text;
    t.classList.add('show');
    clearTimeout(t._t);
    t._t = setTimeout(function () { t.classList.remove('show'); }, 1800);
  }
  function copy(text) {
    function done() { toast('Скопировано'); }
    function fallback() {
      var ta = h('textarea', { style: 'position:fixed;left:-9999px;top:0' }, text);
      document.body.appendChild(ta);
      ta.select();
      try { document.execCommand('copy'); done(); } catch (e) { /* ignore */ }
      ta.remove();
    }
    if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(text).then(done, fallback);
    else fallback();
  }

  // ===== мелкие компоненты =====
  function pill(cls, text) { return h('span', { class: 'pill s-' + cls }, h('i', { class: 'dot' }), text); }

  // Статус приходит от движка. Поддерживаем старые названия в данных макета.
  var aliases = { reviewing: 'review', drafting: 'writing', aborted: 'cancelled' };
  function shownStatus(r) {
    return Object.hasOwn(aliases, r.status) ? aliases[r.status] : r.status;
  }
  function groupFor(r) {
    var st = shownStatus(r);
    if (st === 'done' || st === 'cancelled') return 'closed';
    if (st === 'review' || (st === 'writing' && r.live)) return 'active';
    return 'waiting';
  }
  function statusPill(r) {
    var st = shownStatus(r);
    if (!Object.hasOwn(STATUS, st)) return pill('neutral', 'Неизвестный статус · ' + (st || '?'));
    if (st === 'waiting') return pill('waiting', D.openAsks(r.id).length ? REASON[r.reason] || 'ждёт решения' : 'ждёт продолжения');
    if (st === 'writing' && !r.live) return pill('waiting', 'ждёт сдачи');
    return pill(STATUS[st].cls, STATUS[st].label);
  }
  function pillRound(r) {
    if (r.round === 0) return null;
    return pill('round', groupFor(r) === 'active' ? 'круг ' + r.round + ' из ' + r.maxRounds : r.round + ' ' + plural(r.round, 'круг', 'круга', 'кругов'));
  }
  function sevChip(i) { return h('span', { class: 'sev sev-' + i.severity }, i.severity); }
  function issueChip(state) { return h('span', { class: 'istate ist-' + ISSUE[state][1] }, ISSUE[state][0]); }
  function runningNode(r) {
    var found = null;
    Object.keys(r.nodeStatus || {}).forEach(function (k) { if (r.nodeStatus[k] === 'running') found = k; });
    return found;
  }

  // ===== граф =====
  function renderGraph(container, g, opts) {
    container.innerHTML = '';
    container.style.width = g.width + 'px';
    container.style.height = g.height + 'px';
    container.classList.toggle('neutral', !!opts.neutral);
    container.classList.toggle('compact', !!opts.compact);

    var ns = 'http://www.w3.org/2000/svg';
    var svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('class', 'wires');
    svg.setAttribute('width', g.width);
    svg.setAttribute('height', g.height);
    svg.setAttribute('viewBox', '0 0 ' + g.width + ' ' + g.height);
    svg.innerHTML = '<defs>' +
      '<marker id="arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 1 L9 5 L0 9 z"/></marker>' +
      '<marker id="arr-on" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 1 L9 5 L0 9 z"/></marker>' +
      '</defs>';
    container.appendChild(svg);

    var countPos = D.graph.count[opts.compact ? 'compact' : 'full'];
    g.edges.forEach(function (e) {
      var n = (opts.taken && opts.taken[e.key]) || 0;
      var on = n > 0 && !opts.neutral;
      var p = document.createElementNS(ns, 'path');
      p.setAttribute('d', e.d);
      p.setAttribute('class', 'wire' + (on ? ' on' : '') + (e.back ? ' back' : ''));
      p.setAttribute('marker-end', 'url(#' + (on ? 'arr-on' : 'arr') + ')');
      svg.appendChild(p);
      if (e.label && !opts.compact) {
        var t = document.createElementNS(ns, 'text');
        t.setAttribute('x', e.lx);
        t.setAttribute('y', e.ly);
        t.setAttribute('class', 'wlabel' + (on ? ' on' : ''));
        t.setAttribute('text-anchor', e.anchor || 'middle');
        t.textContent = e.label;
        svg.appendChild(t);
      }
      var pos = countPos[e.key];
      if (on && n > 1 && pos) {
        var r = opts.compact ? 8 : 9;
        var c = document.createElementNS(ns, 'g');
        c.setAttribute('class', 'wcount');
        c.innerHTML = '<circle cx="' + pos[0] + '" cy="' + pos[1] + '" r="' + r + '"/><text x="' + pos[0] + '" y="' + (pos[1] + 3.5) + '">' + n + '</text>';
        svg.appendChild(c);
      }
    });

    var sr = g.startR || 7;
    container.appendChild(h('div', { class: 'gstart', style: 'left:' + (g.start.x - sr) + 'px;top:' + (g.start.y - sr) + 'px;width:' + (2 * sr) + 'px;height:' + (2 * sr) + 'px', title: 'start' }));

    Object.keys(g.nodes).forEach(function (name) {
      var pos = g.nodes[name];
      var st = opts.neutral ? 'idle' : (opts.status[name] || 'pending');
      var card = h('div', {
        class: 'gnode st-' + st + (opts.selected === name ? ' sel' : ''),
        'data-node': name,
        style: 'left:' + pos.x + 'px;top:' + pos.y + 'px;width:' + g.card.w + 'px;height:' + g.card.h + 'px'
      }, h('div', { class: 'gname' }, h('i', { class: 'dot' }), pos.label || name));
      if (!opts.compact) {
        card.appendChild(h('div', { class: 'gcap' }, pos.caption));
        if (!opts.neutral && opts.sub && opts.sub[name]) card.appendChild(h('div', { class: 'gsub' }, opts.sub[name]));
      }
      if (opts.onSelect) card.addEventListener('click', function () { opts.onSelect(name); });
      container.appendChild(card);
    });
  }

  // ===== лента событий =====
  function feedRow(e) {
    switch (e.kind) {
      case 'start':
        return h('div', { class: 'fev k-start' },
          h('span', { class: 'ftag' }, 'запуск'),
          h('span', { class: 'mono small muted' }, [e.harness, e.model, e.session_id ? 'сессия ' + e.session_id : ''].filter(Boolean).join(' · ')));
      case 'note':
        return h('div', { class: 'fev k-note' }, h('span', { class: 'ftag' }, 'движок'), e.text);
      case 'message':
        return h('div', { class: 'fev k-message' }, h('span', { class: 'favatar' }), h('div', { class: 'fbubble' }, e.text));
      case 'tool': {
        var row = h('div', { class: 'fev k-tool st-' + e.status, 'data-tid': e.id || null },
          h('span', { class: 'ficon' }),
          h('span', { class: 'ftool' }, e.tool),
          h('span', { class: 'ftitle mono' }, e.title),
          e.ms != null ? h('span', { class: 'fms' }, fmtMs(e.ms)) : null
        );
        if (e.detail) row.appendChild(h('details', { class: 'fdet' }, h('summary', null, 'вывод'), h('pre', { class: 'code' }, e.detail)));
        return row;
      }
      case 'edit':
        return h('div', { class: 'fev k-edit' },
          h('span', { class: 'ficon' }),
          h('span', { class: 'fchip mono' }, e.file),
          h('span', { class: 'plus' }, '+' + e.add),
          h('span', { class: 'minus' }, '−' + e.del));
      case 'usage':
        return h('div', { class: 'fev k-usage' }, 'токены за ход · вход ' + fmtInt(e.input) + ' · выход ' + fmtInt(e.output) + ' · кэш ' + fmtInt(e.cached));
      case 'done':
        return h('div', { class: 'fev k-done' + (e.ok ? '' : ' bad') }, e.ok ? 'шаг завершён · ' + fmtDurMs(e.ms) : 'шаг завершён с ошибкой');
      case 'error':
        return h('div', { class: 'fev k-error' }, 'ошибка: ' + e.message);
    }
    return h('div', { class: 'fev' }, JSON.stringify(e));
  }

  function appendFeed(box, e, follow) {
    if (e.kind === 'tool' && e.id) {
      var prev = box.querySelector('[data-tid="' + e.id + '"]');
      if (prev) {
        if (e.status !== 'running') {
          prev.className = 'fev k-tool st-' + e.status;
          var ms = prev.querySelector('.fms');
          if (!ms) { ms = h('span', { class: 'fms' }); prev.insertBefore(ms, prev.querySelector('.fdet')); }
          ms.textContent = fmtMs(e.ms);
          if (e.detail && !prev.querySelector('.fdet')) prev.appendChild(h('details', { class: 'fdet' }, h('summary', null, 'вывод'), h('pre', { class: 'code' }, e.detail)));
        }
        return;
      }
    }
    box.appendChild(feedRow(e));
    if (follow) box.scrollTop = box.scrollHeight;
  }

  function diffBlock(text) {
    var pre = h('pre', { class: 'code diff' });
    text.split('\n').forEach(function (line) {
      var cls = line.charAt(0) === '+' ? 'add' : line.charAt(0) === '-' ? 'del' : line.charAt(0) === '@' ? 'hunk' : '';
      append(pre, [h('span', { class: cls }, line), '\n']);
    });
    return pre;
  }

  // ===== результаты шагов =====
  function issueCard(i) {
    return h('div', { class: 'issue' },
      h('div', { class: 'issue-head' }, sevChip(i), h('span', { class: 'kcap' }, KIND_ISSUE[i.kind] || ''), h('span', { class: 'issue-title' }, i.title),
        h('span', { class: 'issue-id mono muted' }, i.id || '')),
      h('div', { class: 'issue-where mono' }, i.file + (i.line ? ':' + i.line : '')),
      i.rationale ? h('div', { class: 'issue-why' }, i.rationale) : null,
      i.suggested_fix ? h('div', { class: 'issue-fix' }, h('b', null, 'Предложение: '), i.suggested_fix) : null
    );
  }

  function reviewResult(r) {
    var box = h('div', { class: 'result' });
    var approve = r.verdict === 'approve';
    box.appendChild(h('div', { class: 'verdict' },
      pill(approve ? 'ok' : 'warn', r.verdict + (approve ? ' — замечаний нет' : '')),
      h('span', { class: 'verdict-text' }, r.summary)));
    if (r.changes && r.changes.length) {
      box.appendChild(h('h4', null, 'Изменения поведения · ' + r.changes.length));
      var ul0 = h('ul', { class: 'prev' });
      r.changes.forEach(function (c) {
        ul0.appendChild(h('li', null,
          h('span', { class: 'istate ist-' + (c.basis === 'none' ? (c.risk === 'safe' ? 'ok' : 'escalated') : 'fixed') },
            c.basis === 'task' ? 'задача' : c.basis === 'fix' ? 'исправление' : 'сверх задачи'),
          c.what,
          c.basis === 'none' && c.risk === 'safe' && c.why ? h('span', { class: 'muted' }, ' — ' + c.why) : null));
      });
      box.appendChild(ul0);
    }
    if (r.issues.length) {
      box.appendChild(h('h4', null, 'Новые замечания · ' + r.issues.length));
      r.issues.forEach(function (i) { box.appendChild(issueCard(i)); });
    }
    if (r.previous.length) {
      box.appendChild(h('h4', null, 'Прежние замечания'));
      var ul = h('ul', { class: 'prev' });
      r.previous.forEach(function (p) {
        ul.appendChild(h('li', null,
          h('span', { class: 'mono muted' }, p.id),
          h('span', { class: 'istate ist-' + PREV[p.status][1] }, PREV[p.status][0]),
          p.comment ? h('span', { class: 'muted' }, ' — ' + p.comment) : null));
      });
      box.appendChild(ul);
    }
    return box;
  }

  function writerResult(e) {
    var r = e.result;
    var box = h('div', { class: 'result' });
    box.appendChild(h('div', { class: 'verdict' },
      pill('ok', 'отчёт хода'),
      r.ready ? h('span', { class: 'istate ist-ok' }, 'ready') : null,
      h('span', { class: 'verdict-text' }, r.summary)));
    if (r.fixes.length) {
      box.appendChild(h('h4', null, 'Исправлено · ' + r.fixes.length));
      var ul = h('ul', { class: 'prev' });
      r.fixes.forEach(function (f) { ul.appendChild(h('li', null, h('span', { class: 'mono muted' }, f.id), f.what)); });
      box.appendChild(ul);
    }
    if (r.declined.length) {
      box.appendChild(h('h4', null, 'Отклонено · ' + r.declined.length));
      var ul2 = h('ul', { class: 'prev' });
      r.declined.forEach(function (f) { ul2.appendChild(h('li', null, h('span', { class: 'mono muted' }, f.id), f.reason)); });
      box.appendChild(ul2);
    }
    if (r.assumptions && r.assumptions.length) {
      box.appendChild(h('h4', null, 'Допущения · ' + r.assumptions.length));
      var ul3 = h('ul', { class: 'prev' });
      r.assumptions.forEach(function (a) { ul3.appendChild(h('li', null, a)); });
      box.appendChild(ul3);
    }
    if (e.diff) {
      box.appendChild(h('h4', null, 'Дифф круга'));
      box.appendChild(diffBlock(e.diff));
    }
    return box;
  }

  function gateResult(r) {
    var box = h('div', { class: 'result' }, h('div', { class: 'verdict' }, pill(r.pass ? 'ok' : 'warn', r.pass ? 'pass' : 'fail'), h('span', { class: 'verdict-text mono' }, r.command)));
    box.appendChild(h('pre', { class: 'code' }, r.output));
    return box;
  }

  function triageResult(run, r) {
    var box = h('div', { class: 'result' });
    box.appendChild(h('div', { class: 'verdict' },
      pill(r.decision === 'continue' ? 'running' : (r.outcome === 'converged' ? 'ok' : 'warn'), r.decision),
      r.outcome ? h('span', { class: 'istate ist-' + OUTCOME[r.outcome][1] }, OUTCOME[r.outcome][0]) : null,
      h('span', { class: 'verdict-text muted' }, outcomeText(r.outcome))));
    if (r.blocking.length) {
      box.appendChild(h('h4', null, 'Блокирующие · ' + r.blocking.length));
      var ul = h('ul', { class: 'prev' });
      r.blocking.forEach(function (id) {
        var it = run.ledger.filter(function (x) { return x.id === id; })[0];
        ul.appendChild(h('li', null, h('span', { class: 'mono muted' }, id), it ? it.title : ''));
      });
      box.appendChild(ul);
    }
    return box;
  }

  function outcomeText(o) {
    if (!o) return 'есть блокирующие замечания — назад к writer';
    if (o === 'converged') return 'блокирующих замечаний нет — к публикации';
    if (o === 'exhausted') return 'круги кончились, блокирующие замечания остались';
    return 'спор вышел из цикла — нужен человек';
  }

  function publishResult(r) {
    return h('div', { class: 'result' },
      h('div', { class: 'verdict' }, pill('ok', 'Draft MR создан'), h('a', { class: 'mono small', href: r.mr.url }, r.mr.url)),
      h('div', { class: 'muted' }, 'Заголовок: ' + r.title));
  }

  function renderResult(run, e) {
    if (!e || !e.result) return h('div', { class: 'empty' }, e && e.status === 'running' ? 'Шаг ещё работает — результата нет.' : 'Результата нет.');
    var r = e.result;
    if (r.verdict) return reviewResult(r);
    if (r.fixes) return writerResult(e);
    if (r.pass !== undefined) return gateResult(r);
    if (r.decision) return triageResult(run, r);
    if (r.mr) return publishResult(r);
    return h('div', { class: 'empty' }, 'Результат: ' + JSON.stringify(r));
  }

  // ===== вопрос =====
  function askCard(a, run, onChange) {
    var el = h('article', { class: 'ask' + (a.state === 'open' ? ' open' : ' answered'), 'data-ask': a.id });
    el.appendChild(h('div', { class: 'ask-head' },
      statusPill(run),
      run ? h('a', { class: 'mono b', href: run.href || '#' }, run.slug) : null,
      h('span', { class: 'muted small' }, (FROM[a.from] || a.from) + ' · ' + a.at),
      h('span', { class: 'ask-id mono' }, 'вопрос ' + a.id)));
    if (a.state === 'answered') {
      el.appendChild(h('div', { class: 'ask-done' },
        h('span', { class: 'ficon ok' }), a.title,
        h('span', { class: 'muted' }, ' · Ответ записан · '), h('b', null, a.answer.text)));
      return el;
    }
    el.appendChild(h('div', { class: 'ask-title' }, a.title));
    el.appendChild(h('p', { class: 'ask-text' }, a.text));
    if (a.source) el.appendChild(h('span', { class: 'ask-source mono' }, a.source));
    if (a.sides) {
      el.appendChild(h('div', { class: 'd-sides' },
        h('div', { class: 'd-side' }, h('div', { class: 'd-who' }, h('i', { class: 'agent-mark writer-mark', 'aria-hidden': 'true' }, 'W'), 'writer'), a.sides.writer),
        h('div', { class: 'd-side' }, h('div', { class: 'd-who' }, h('i', { class: 'agent-mark reviewer-mark', 'aria-hidden': 'true' }, 'O'), a.reviewer || 'reviewer'), a.sides.reviewer)));
    }
    function answer(n, text) {
      D.answer(a.id, n, text);
      toast('Ответ записан');
      onChange();
    }
    el.appendChild(h('div', { class: 'ask-opts' }, a.options.map(function (o, i) {
      return h('button', { class: 'btn', type: 'button', onclick: function () { answer(i + 1); } }, o);
    })));
    var inp = h('input', { placeholder: 'Свой ответ…', 'aria-label': 'Свой ответ' });
    inp.addEventListener('keydown', function (ev) { if (ev.key === 'Enter' && inp.value.trim()) answer(null, inp.value.trim()); });
    el.appendChild(h('div', { class: 'ask-free' }, inp, h('button', { class: 'btn', type: 'button', onclick: function () { if (inp.value.trim()) answer(null, inp.value.trim()); } }, 'Ответить')));
    el.appendChild(h('div', { class: 'ask-cli mono' }, 'Ответ в макете виден только в этой вкладке.'));
    return el;
  }

  function taskCard(run) {
    var title = run.task.replace(' ' + run.slug, '').replace(/\.$/, '');
    var meta = h('div', { class: 'board-card-meta' }, h('span', null, run.repo));
    if (run.mr) meta.appendChild(h('a', { class: 'card-mr', href: run.mr.url }, 'MR !' + run.mr.iid));
    return h('article', { class: 'board-card' },
      h('div', { class: 'board-card-head' }, h('span', { class: 'mono' }, run.slug), statusPill(run)),
      h('h3', null, h('a', { class: 'card-link', href: run.href, 'aria-label': run.slug + ' · ' + title }, title)),
      h('p', { class: 'card-preview' }, run.description),
      meta);
  }

  function pageHome() {
    var board = document.getElementById('task-board');
    var search = document.getElementById('task-search');
    var groups = [
      { name: 'Ждут меня', style: 'waiting' },
      { name: 'В работе', style: 'active' },
      { name: 'Завершённые', style: 'closed' }
    ];
    search.value = (history.state || {}).query || '';

    function render() {
      history.replaceState({ query: search.value }, '');
      var query = search.value.trim().toLocaleLowerCase('ru');
      var runs = D.listRuns();
      var visible = runs.filter(function (run) {
        return [run.slug, run.task, run.description, run.repo].join(' ').toLocaleLowerCase('ru').includes(query);
      });
      board.replaceChildren();
      groups.forEach(function (group) {
        var tasks = visible.filter(function (run) { return groupFor(run) === group.style; });
        var headingId = 'group-' + group.style;
        var section = h('section', { class: 'board-column ' + group.style, 'aria-labelledby': headingId },
          h('header', { class: 'board-column-head' },
            h('h2', { id: headingId }, group.name), h('span', { class: 'board-count' }, tasks.length)));
        tasks.forEach(function (run) { section.appendChild(taskCard(run)); });
        if (!tasks.length) section.appendChild(h('p', { class: 'board-empty' }, query ? 'Совпадений нет' : 'Пока нет задач'));
        board.appendChild(section);
      });
    }
    search.addEventListener('input', render);
    render();
    window.addEventListener('pageshow', function (event) {
      if (event.persisted) { D.restoreAnswers(); render(); }
    });
  }

  // ===== задача =====
  function pageRun() {
    var q = params();
    var run = D.getRun(q.run, q.state);
    var t0 = Date.now();
    var ui = {
      view: ['overview', 'history', 'issues'].includes(q.view) ? q.view : (q.node || q.tab ? 'history' : 'overview'),
      node: q.node && Object.hasOwn(run.nodeStatus, q.node) ? q.node : (run.defaultNode || 'writer'),
      tab: TABS.some(function (t) { return t[0] === q.tab; }) ? q.tab : 'feed',
      execIdx: null
    };
    var liveTimer = null, hint = null, openIssues = {};

    function cur() {
      var n = run.nodes[ui.node];
      if (!n || !n.execs.length) return null;
      if (ui.execIdx == null || ui.execIdx >= n.execs.length) ui.execIdx = n.execs.length - 1;
      return n.execs[ui.execIdx];
    }

    function durationText(e) {
      var from = D.clock(e.start);
      if (e.status === 'running') return from + ' → идёт ' + fmtDur(run.elapsedSec + (Date.now() - t0) / 1000 - e.start);
      if (e.durMs == null) return from + ' → прерван';
      return from + ' → ' + fmtDurMs(e.durMs);
    }

    function syncUrl() {
      var p = new URLSearchParams();
      if (run.stub) p.set('run', run.id); else p.set('state', run.state);
      p.set('view', ui.view);
      p.set('node', ui.node);
      p.set('tab', ui.tab);
      history.replaceState(null, '', 'run.html?' + p.toString());
    }

    function renderHead() {
      var c = document.getElementById('head');
      c.innerHTML = '';
      var title = run.task.replace(' ' + run.slug, '').replace(/\.$/, '');
      var left = h('div', { class: 'runbar-left' },
        h('div', { class: 'runbar-pills' }, statusPill(run), pillRound(run)),
        h('h1', { class: 'run-title' }, title),
        h('p', { class: 'record-description' }, run.description));
      var props = document.getElementById('properties');
      props.replaceChildren();
      var rows = [['Репозиторий', run.repo], ['Базовая ветка', run.base], ['Ветка задачи', run.branch],
        ['Длительность', h('span', { id: 'clock' }, fmtDur(run.elapsedSec))]];
      if (run.tokens.input) rows.push(['Токены', fmtTokens(run.tokens)]);
      rows.forEach(function (row) { append(props, h('dt', null, row[0]), h('dd', null, row[1])); });
      if (run.fullTask) left.appendChild(h('details', { class: 'task-full' }, h('summary', null, 'Задача целиком'), h('pre', { class: 'code' }, run.fullTask)));

      var right = h('div', { class: 'runbar-right' });
      right.appendChild(h('button', { class: 'btn', type: 'button', onclick: function () { hint = hint === 'attach' ? null : 'attach'; renderHead(); } }, 'hz attach'));
      right.appendChild(menu());
      c.appendChild(h('div', { class: 'runbar' }, left, right));
      if (hint) {
        var value = hint === 'worktree' ? run.worktree : 'hz ' + hint + ' ' + run.id;
        var label = { attach: 'Открыть сессию writer', review: 'Продолжить в терминале', worktree: 'Каталог задачи' };
        c.appendChild(h('div', { class: 'hintline' }, h('span', { class: 'muted small' }, label[hint]),
          h('code', { class: 'mono' }, value),
          h('button', { class: 'btn btn-mini', type: 'button', onclick: function () { copy(value); } }, 'Копировать')));
      }
    }

    function menu() {
      var m = h('details', { class: 'menu' }, h('summary', { class: 'btn btn-ghost', title: 'Ещё' }, '⋯'));
      var list = h('div', { class: 'menu-list' });
      var st = shownStatus(run);
      if (groupFor(run) === 'active') list.appendChild(h('button', { type: 'button', onclick: doStop }, 'Остановить'));
      if (st === 'waiting' || st === 'taken' || (st === 'writing' && !run.live)) list.appendChild(h('button', { type: 'button', onclick: doContinue }, 'Продолжить'));
      list.appendChild(h('button', { type: 'button', onclick: function () { hint = 'worktree'; renderHead(); } }, 'Открыть worktree'));
      if (groupFor(run) !== 'closed') list.appendChild(h('button', { type: 'button', class: 'danger', onclick: doAbort }, 'Отменить задачу'));
      if (!run.stub) {
        // переключатель состояний — только для макета
        list.appendChild(h('div', { class: 'menu-sep' }));
        list.appendChild(h('div', { class: 'ds-lbl menu-lbl' }, 'Состояние макета'));
        [['A', 'на ревью'], ['B', 'ждёт решения'], ['C', 'готово']].forEach(function (it) {
          list.appendChild(h('a', { class: 'menu-link' + (run.state === it[0] ? ' on' : ''), href: 'run.html?state=' + it[0] }, it[0] + ' · ' + it[1]));
        });
      }
      m.appendChild(list);
      return m;
    }

    function renderSteps() {
      // Полоса этапов вместо карты графа: клик по этапу показывает его результат.
      var c = document.getElementById('steps');
      c.innerHTML = '';
      var now = document.getElementById('now');
      now.innerHTML = '';
      var st = shownStatus(run), running = runningNode(run);
      var head = st === 'writing' ? (run.live ? 'Сессия writer открыта в терминале' : 'Можно сдать на ревью')
        : st === 'done' ? (run.mr ? 'Создан Draft MR !' + run.mr.iid : 'Готово · ' + run.branch)
        : st === 'cancelled' ? 'Задача отменена'
        : st === 'taken' ? 'Задача у тебя'
        : st === 'waiting' ? 'Цикл приостановлен · круг ' + run.round
        : running ? 'Круг ' + run.round + ' из ' + run.maxRounds + ' · работает ' + running
        : 'Круг ' + run.round + ' из ' + run.maxRounds;
      append(now, h('span', { class: 'now-text' }, head),
        st === 'review' ? h('span', { class: 'muted small' }, 'цикл идёт сам, тебя позовут только при споре о блокере') : null);
      var byStatus = { pending: 'ждёт', ok: 'готово', running: 'работает', fail: 'fail', error: 'ошибка' };
      D.steps.forEach(function (s) {
        var st = (run.nodeStatus || {})[s.id] || 'pending';
        var sub = (run.nodeSub || {})[s.id] || byStatus[st] || '';
        c.appendChild(h('button', {
          class: 'stage st-' + st + (ui.view === 'history' && ui.node === s.id ? ' sel' : ''), type: 'button', title: s.id, 'data-node': s.id,
          onclick: function () { ui.node = s.id; ui.execIdx = null; ui.view = 'history'; renderAll(); }
        },
          h('div', { class: 'stage-name' }, h('i', { class: 'dot' }), s.label),
          h('div', { class: 'stage-sub' }, sub)));
      });
    }

    function renderPanel() {
      if (liveTimer) { clearInterval(liveTimer); liveTimer = null; }
      var p = document.getElementById('panel');
      p.innerHTML = '';
      if (run.stub || !run.nodes[ui.node]) {
        p.appendChild(h('div', { class: 'empty' }, ['В макете подробные данные есть только у задачи SUP-123 — ', h('a', { href: 'run.html' }, 'открыть'), '.']));
        return;
      }
      var n = run.nodes[ui.node], e = cur();
      var head = h('div', { class: 'panel-head' },
        h('div', { class: 'panel-title' },
          h('i', { class: 'dot st-' + (e ? e.status : 'pending') }),
          h('span', { class: 'mono b' }, ui.node),
          h('span', { class: 'kcap' }, NODE_KIND[n.kind] + (n.harness ? ' · ' + n.harness : '')),
          e ? h('span', { class: 'muted small' }, durationText(e)) : null),
        e ? h('div', { class: 'rounds' }, n.execs.map(function (x, i) {
          return h('button', { class: 'chip' + (i === ui.execIdx ? ' sel' : ''), type: 'button', onclick: function () { ui.execIdx = i; renderPanel(); syncUrl(); } },
            x.round == null ? 'публикация' : 'круг ' + x.round + (x.attempt > 1 ? ' · повтор' : ''));
        })) : null);
      p.appendChild(head);
      if (!e) { p.appendChild(h('div', { class: 'empty' }, 'Шаг ещё не запускался.')); return; }

      p.appendChild(h('div', { class: 'tabs' }, TABS.map(function (t) {
        return h('button', { class: 'tab' + (ui.tab === t[0] ? ' on' : ''), type: 'button', onclick: function () { ui.tab = t[0]; renderPanel(); syncUrl(); } }, t[1]);
      })));
      var body = h('div', { class: 'tabbody' });
      if (ui.tab === 'feed') {
        var box = h('div', { class: 'feed' });
        e.events.forEach(function (x) { appendFeed(box, x, false); });
        body.appendChild(box);
        if (e.status === 'running') body.appendChild(h('div', { class: 'feed-note' }, 'Лента живая: события приходят по мере работы харнеса.'));
      } else if (ui.tab === 'prompt') {
        body.appendChild(h('pre', { class: 'code' }, e.prompt || '—'));
      } else if (ui.tab === 'result') {
        body.appendChild(renderResult(run, e));
      } else {
        body.appendChild(h('div', { class: 'feed-note' }, 'Родной поток харнеса, сокращённо. Из него адаптер собирает общий журнал во вкладке «Лента».'));
        body.appendChild(h('pre', { class: 'code small' }, e.raw || '—'));
      }
      p.appendChild(body);

      if (e.status === 'running' && e.live && e.live.pending.length) {
        liveTimer = setInterval(function () {
          var x = cur();
          if (!x || !x.live || !x.live.pending.length) { clearInterval(liveTimer); liveTimer = null; return; }
          var next = x.live.pending.shift();
          x.events.push(next);
          var feedBox = p.querySelector('.feed');
          if (feedBox) appendFeed(feedBox, next, true);
        }, e.live.everyMs || 1300);
      }
    }

    function renderAsks() {
      var c = document.getElementById('asks');
      c.innerHTML = '';
      var list = D.asks.filter(function (a) { return (run.askIds || []).indexOf(a.id) >= 0; });
      var openAsks = list.filter(function (a) { return a.state === 'open'; });
      c.style.display = list.length ? '' : 'none';
      c.appendChild(h('div', { class: 'panel-head' }, h('h2', { class: 'panel-title' }, 'Вопросы'), h('span', { class: 'muted small' }, openAsks.length ? 'открытых: ' + openAsks.length : 'открытых нет')));
      var body = h('div', { class: 'panel-body' });
      if (!list.length) body.appendChild(h('div', { class: 'empty' }, 'Вопросов по этой задаче не было.'));
      openAsks.forEach(function (a) { body.appendChild(askCard(a, run, renderAll)); });
      list.filter(function (a) { return a.state !== 'open'; }).forEach(function (a) { body.appendChild(askCard(a, run, function () {})); });
      c.appendChild(body);

    }

    function renderOutcome() {
      var c = document.getElementById('outcome');
      c.innerHTML = '';
      var st = shownStatus(run);
      var stopped = st === 'waiting' || st === 'done';
      c.appendChild(h('div', { class: 'panel-head' },
        h('h2', { class: 'panel-title' }, stopped ? 'Итоги ревью' : 'Цикл ревью'),
        h('span', { class: 'muted small' }, run.round ? 'кругов: ' + run.round + ' из ' + run.maxRounds : '')));
      var body = h('div', { class: 'panel-body outcome' });
      var o = run.outcome;
      if (o) {
        body.appendChild(h('div', { class: 'oc-chips' },
          h('span', { class: 'oc-chip' }, [o.remarks, plural(o.remarks, 'замечание', 'замечания', 'замечаний')].join(' ')),
          h('span', { class: 'oc-chip ok' }, 'исправлено ' + o.fixed),
          (o.accepted + o.disputedClosed.length) ? h('span', { class: 'oc-chip ok' }, 'объяснение принято ' + (o.accepted + o.disputedClosed.length)) : null,
          o.escalated ? h('span', { class: 'oc-chip esc' }, 'нужно решение ' + o.escalated) : null,
          o.open ? h('span', { class: 'oc-chip open' }, 'открыто ' + o.open) : null));
        if (o.openBlocking.length && !D.openAsks(run.id).length) {
          body.appendChild(h('h4', null, 'Осталось блокирующим'));
          o.openBlocking.forEach(function (i) { body.appendChild(h('div', { class: 'oc-item' }, issueChip(i.history[i.history.length - 1][1]), i.title)); });
        }
        if (o.assumptions.length) {
          body.appendChild(h('h4', null, 'Допущения writer'));
          o.assumptions.forEach(function (a) { body.appendChild(h('div', { class: 'oc-item' }, a)); });
        }
        var extra = [];
        if (o.unasked.length) {
          extra.push(h('div', { class: 'oc-sec' }, h('div', { class: 'ds-lbl' }, 'Изменения сверх задачи · ' + o.unasked.length),
            o.unasked.map(function (u) { return h('div', { class: 'oc-item' }, u.what, u.why ? h('span', { class: 'muted' }, ' — ' + u.why) : null); })));
        }
        if (run.criteria) {
          var proven = st === 'done' || st === 'waiting';
          extra.push(h('div', { class: 'oc-sec' }, h('div', { class: 'ds-lbl' }, 'Критерии из пакета задачи'),
            run.criteria.items.map(function (it) {
              return h('div', { class: 'oc-item crit' },
                h('span', { class: 'istate ' + (proven ? 'ist-ok' : 'ist-fixed') }, proven ? 'доказано гейтом' : 'проверит гейт'),
                it.text, h('span', { class: 'mono small muted proof' }, it.proof));
            }),
            h('div', { class: 'oc-item crit' }, h('span', { class: 'istate ist-ok' }, 'границы соблюдены'),
              h('span', { class: 'mono small muted proof' }, run.criteria.scope))));
        }
        if (extra.length) {
          var det = h('details', { class: 'oc-more' }, h('summary', null, 'Подробнее: критерии и изменения'));
          extra.forEach(function (x) { det.appendChild(x); });
          body.appendChild(det);
        }
      }
      if (st === 'review') {
        var reviewers = h('div', { class: 'reviewer-list' });
        D.steps.filter(function (step) { return step.id.startsWith('review.'); }).forEach(function (step) {
          var name = step.id === 'review.codex' ? 'Codex' : 'OpenCode';
          var state = run.nodeStatus[step.id];
          var detail = (run.nodeSub || {})[step.id] || (state === 'pending' ? 'ожидает запуска' : state === 'running' ? 'проверяет' : 'завершено');
          reviewers.appendChild(h('button', { type: 'button', onclick: function () {
            ui.node = step.id; ui.view = 'history'; ui.execIdx = null; renderAll();
          } }, h('span', { class: 'agent-mark ' + (name === 'Codex' ? 'writer-mark' : 'reviewer-mark') }, name[0]),
          h('b', null, name), h('span', { class: 'muted' }, detail), h('span', { class: 'inspect-arrow', 'aria-hidden': 'true' }, '›')));
        });
        body.prepend(reviewers);
      }
      if (st === 'done' && !run.mr) {
        body.prepend(h('div', { class: 'oc-item' }, 'Изменения в ветке ', h('code', null, run.branch)),
          h('div', { class: 'oc-item' }, 'Рабочий каталог ', h('code', null, run.worktree)));
      }
      if (run.mr) body.prepend(h('a', { class: 'btn mr-link', href: run.mr.url }, 'Draft MR !' + run.mr.iid));
      c.appendChild(body);
    }

    function renderLedger() {
      var c = document.getElementById('ledger');
      c.innerHTML = '';
      var total = run.ledger.length;
      c.appendChild(h('div', { class: 'panel-head' }, h('h2', { class: 'panel-title' }, 'Замечания'),
        h('span', { class: 'muted small' }, total ? total + ' · исправлено ' + run.counts.fixed + ' · открыто ' + run.counts.open : '')));
      var body = h('div', { class: 'ledger-list' });
      if (!total) { body.appendChild(h('div', { class: 'empty' }, run.stub ? 'В макете реестр показан только у задачи SUP-123.' : 'Замечаний нет.')); }
      run.ledger.forEach(function (i) {
        var last = i.history[i.history.length - 1][1];
        var row = h('div', { class: 'lrow' + (last === 'escalated' || last === 'disputed' ? ' attention' : '') });
        var head = h('button', { class: 'lrow-head', type: 'button', onclick: function () { openIssues[i.id] = !openIssues[i.id]; renderLedger(); } },
          sevChip(i),
          h('span', { class: 'lrow-title' }, i.title),
          h('span', { class: 'lrow-where mono' }, (KIND_ISSUE[i.kind] ? KIND_ISSUE[i.kind] + ' · ' : '') + i.file + (i.line ? ':' + i.line : '')),
          issueChip(last));
        row.appendChild(head);
        if (openIssues[i.id]) {
          row.appendChild(h('div', { class: 'ldetail' },
            i.rationale ? h('p', null, i.rationale) : null,
            h('div', { class: 'hist' }, i.history.map(function (hh) { return h('span', { class: 'hitem' }, h('span', { class: 'hr' }, 'r' + hh[0]), ' ', HIST[hh[1]]); })),
            h('div', { class: 'muted small' }, 'поднял: ' + i.by)));
          row.classList.add('open');
        }
        body.appendChild(row);
      });
      c.appendChild(body);
    }

    var views = document.querySelectorAll('[data-view]');
    views.forEach(function (button) {
      button.addEventListener('click', function () { ui.view = button.dataset.view; renderAll(); });
    });
    document.title = run.slug + ' · hz factory';
    document.getElementById('crumb-run').textContent = '/  ' + run.slug;
    document.getElementById('issue-count').textContent = run.ledger.length;
    function renderAll() {
      views.forEach(function (button) {
        var selected = button.dataset.view === ui.view;
        document.getElementById(button.dataset.view).hidden = !selected;
        button.setAttribute('aria-pressed', String(selected));
      });
      renderHead();
      renderSteps();
      if (ui.view === 'history') renderPanel();
      else clearInterval(liveTimer);
      renderOutcome();
      renderAsks();
      renderLedger();
      syncUrl();
    }

    function doStop() {
      if (!confirm('Остановить задачу? Состояние сохранится.')) return;
      toast('В реальной системе: hz stop ' + run.id);
    }
    function doAbort() {
      if (!confirm('Отменить задачу? Ветка и worktree останутся на диске.')) return;
      toast('В реальной системе: hz abort ' + run.id);
    }
    function doContinue() { hint = 'review'; renderHead(); }

    renderAll();
    window.addEventListener('pageshow', function (event) {
      if (event.persisted) { D.restoreAnswers(); renderAll(); }
    });

    setInterval(function () {
      var el = document.getElementById('clock');
      if (el && run.timer && shownStatus(run) === 'review') el.textContent = fmtDur(run.elapsedSec + (Date.now() - t0) / 1000);
    }, 1000);
  }

  // ===== терминал =====
  function pageTerminal() {
    var c = document.getElementById('path');
    c.innerHTML = '';
    D.terminal.forEach(function (s, i) {
      c.appendChild(h('li', { class: 'step' },
        h('div', { class: 'step-info' },
          h('div', { class: 'ds-lbl' }, 'Шаг ' + (i + 1)),
          h('h2', null, s.title),
          h('p', null, s.note)),
        h('pre', { class: 'term' },
          h('div', { class: 'term-line prompt' }, '$ ' + s.prompt),
          s.lines.map(function (l) { return h('div', { class: 'term-line k-' + l[0] }, l[1]); }))));
    });
    var other = document.getElementById('other');
    other.appendChild(h('pre', { class: 'term' },
      [['hz ask list', 'открытые вопросы по всем задачам'],
       ['hz ask answer 21 1', 'ответить номером варианта'],
       ['hz ask answer 21 "обойтись, индекс уже есть"', 'ответить своими словами'],
       ['hz note 20261208-1215-sup-123 "транзакцию не добавлять"', 'заметка writer'],
       ['hz attach 20261208-1215-sup-123', 'открыть сессию writer в терминале']]
        .map(function (l) { return [h('div', { class: 'term-line prompt' }, '$ ' + l[0]), h('div', { class: 'term-line k-out' }, '  ' + l[1])]; })));
  }

  // ===== граф =====
  function pageGraph() {
    var q = params();
    var sel = q.node && D.settings[q.node] ? q.node : 'writer';
    renderGraph(document.getElementById('graph'), D.graph.full, {
      status: {}, sub: {}, taken: {}, neutral: true, selected: sel,
      onSelect: function (n) { location.href = 'graph.html?node=' + n; }
    });

    var c = document.getElementById('settings');
    c.innerHTML = '';
    c.appendChild(h('div', { class: 'panel-head' },
      h('div', { class: 'panel-title' }, h('span', { class: 'mono b' }, sel), h('span', { class: 'kcap' }, NODE_KIND[sel === 'writer' ? 'harness' : sel === 'gate' ? 'command' : sel === 'triage' ? 'triage' : sel === 'publish' ? 'action' : 'harness'])),
      h('div', { class: 'ro' }, 'Только чтение. Позже здесь будет редактор')));
    var dl = h('dl', { class: 'settings' });
    Object.keys(D.settings[sel]).forEach(function (k) {
      dl.appendChild(h('dt', { class: 'mono' }, k));
      dl.appendChild(h('dd', null, String(D.settings[sel][k])));
    });
    var body = h('div', { class: 'panel-body' }, dl);
    if (D.settings[sel].preset) {
      body.appendChild(h('p', { class: 'muted small' }, 'Пресет ' + D.settings[sel].preset + ' перекрывается ключами узла: ' +
        Object.keys(D.presets[D.settings[sel].preset]).filter(function (k) { return k in D.settings[sel]; }).join(', ') + '.'));
    }
    c.appendChild(body);

    var dl2 = h('dl', { class: 'settings' });
    D.inputs.forEach(function (i) {
      dl2.appendChild(h('dt', { class: 'mono' }, i.name));
      dl2.appendChild(h('dd', null, h('span', { class: 'mono small' }, i.type + (i.required === 'да' ? ' · обязательно' : '')), i.description ? h('div', { class: 'muted small' }, i.description) : null));
    });
    append(document.getElementById('inputs'),
      h('div', { class: 'panel-head' }, h('h2', { class: 'panel-title' }, 'Входы')),
      h('div', { class: 'panel-body' }, dl2));

    var dl3 = h('dl', { class: 'settings' });
    D.entries.forEach(function (e) {
      dl3.appendChild(h('dt', { class: 'mono' }, e[0]));
      dl3.appendChild(h('dd', null, h('span', { class: 'mono' }, e[1]), h('div', { class: 'muted small' }, e[2])));
    });
    append(document.getElementById('entries'),
      h('div', { class: 'panel-head' }, h('h2', { class: 'panel-title' }, 'Точки входа')),
      h('div', { class: 'panel-body' }, dl3));

    var tb = h('tbody');
    D.graph.full.edges.forEach(function (e) {
      tb.appendChild(h('tr', null,
        h('td', { class: 'mono' }, e.from), h('td', { class: 'mono' }, e.to),
        h('td', { class: 'mono' }, e.when || '—'),
        h('td', { class: 'mono' }, e.key === 'gate>writer:fail' ? 'max 3' : '—')));
    });
    append(document.getElementById('edges'),
      h('div', { class: 'panel-head' }, h('h2', { class: 'panel-title' }, 'Рёбра')),
      h('table', { class: 'table compact' },
        h('thead', null, h('tr', null, ['откуда', 'куда', 'когда', 'лимит'].map(function (x) { return h('th', null, x); }))), tb));
  }

  // ===== тема =====
  function initTheme() {
    var saved = null;
    try { saved = localStorage.getItem('hz-theme'); } catch (e) { /* ignore */ }
    if (saved === 'light' || saved === 'dark') document.documentElement.setAttribute('data-theme', saved);
    var btn = document.getElementById('theme');
    if (!btn) return;
    var m = window.matchMedia('(prefers-color-scheme: dark)');
    function current() { return document.documentElement.getAttribute('data-theme') || (m.matches ? 'dark' : 'light'); }
    function label() { btn.textContent = current() === 'dark' ? '☾' : '☀'; btn.title = 'Тема: ' + (current() === 'dark' ? 'тёмная' : 'светлая') + ' — переключить'; }
    btn.addEventListener('click', function () {
      var next = current() === 'dark' ? 'light' : 'dark';
      document.documentElement.setAttribute('data-theme', next);
      try { localStorage.setItem('hz-theme', next); } catch (e) { /* ignore */ }
      label();
    });
    m.addEventListener('change', label);
    label();
  }

  initTheme();
  var page = document.body.getAttribute('data-page');
  if (page === 'home') pageHome();
  else if (page === 'run') pageRun();
  else if (page === 'terminal') pageTerminal();
  else if (page === 'graph') pageGraph();
})();
