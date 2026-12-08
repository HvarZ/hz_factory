// Живой путеводитель по дизайн-системе hz. Классический скрипт, не модуль.
// Значения читаются из фактически применённых CSS-переменных, поэтому страница
// всегда показывает то, чем окрашен макет. Текст — docs/design-system.md.
(function () {
  'use strict';

  var STEPS = [100, 200, 300, 400, 500, 600, 700, 800, 900, 1000];
  var RU = 'Съешь же ещё этих мягких французских булок, да выпей чаю';
  var EN = 'The quick brown fox jumps over the lazy dog 0123456789';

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

  function css(name) { return getComputedStyle(document.documentElement).getPropertyValue(name).trim(); }

  function swatch(v, name, note) {
    return h('div', { class: 'sw' }, h('i', { style: 'background:var(' + v + ')' }), h('b', null, name), h('span', null, note || css(v)));
  }
  function scale(prefix) {
    return h('div', { class: 'swatches' }, STEPS.map(function (s) { return swatch('--ds-' + prefix + '-' + s, prefix + '-' + s); }));
  }
  function sec(title, note) {
    var s = h('section', { class: 'ds-sec' }, h('h2', null, title), note ? h('p', { class: 'ds-note', style: 'margin:0' }, note) : null);
    append(s, Array.prototype.slice.call(arguments, 2));
    return s;
  }
  function row(label) {
    var r = h('div', { class: 'ds-row' }, h('div', { class: 'ds-lbl' }, label));
    append(r, Array.prototype.slice.call(arguments, 1));
    return r;
  }
  function pill(cls, text) { return h('span', { class: 'pill ' + cls }, h('i', { class: 'dot' }), text); }
  function typeRow(name, spec, style, text) {
    return h('div', { class: 'typerow' },
      h('div', null, h('div', { class: 'ds-lbl' }, name), h('div', { class: 'spec' }, spec)),
      h('div', { style: style }, text));
  }

  function render() {
    var root = document.getElementById('ds');
    root.innerHTML = '';

    /* ---------- цвет ---------- */
    var neutral = sec('Цвет: нейтральный ряд',
      'Шкала Geist. Страница — background-200, карточки — background-100, рамки — gray-400, текст — gray-1000 и gray-900.',
      row('Фон', h('div', { class: 'swatches' }, swatch('--ds-background-100', 'background-100'), swatch('--ds-background-200', 'background-200'))),
      row('Серый', scale('gray')));
    var hues = sec('Цвет: семантические шкалы',
      'Цвет — только сигнал. Каждая шкала читается одинаково: 100–300 фон, 400–600 рамки и точки, 700–800 плотная заливка, 900–1000 текст.',
      row('blue · работает', scale('blue')),
      row('green · готов', scale('green')),
      row('amber · предупреждение', scale('amber')),
      row('red · ошибка', scale('red')),
      row('purple · ждёт решения', scale('purple')));
    var roles = sec('Цвет: роли',
      'Роли — то, что используют компоненты. Смена темы меняет шкалы, роли остаются.', h('div', { class: 'swatches' }, [
        ['--bg', 'bg · страница'], ['--surface', 'surface · карточка'], ['--surface-2', 'surface-2 · вложенный блок'],
        ['--line', 'line · рамка'], ['--line-strong', 'line-strong · наведение'],
        ['--ink', 'ink · основной текст'], ['--ink-2', 'ink-2 · вторичный'], ['--ink-3', 'ink-3 · читаемый третичный'],
        ['--ink-disabled', 'ink-disabled · плейсхолдер'], ['--focus', 'focus · кольцо фокуса']
      ].map(function (p) { return swatch(p[0], p[1]); })));

    /* ---------- статусы ---------- */
    var nodes = h('div', { style: 'position:relative;height:96px;overflow-x:auto' });
    [['pending', 'ждёт', 0], ['running', 'работает', 180], ['ok', 'готов', 360], ['fail', 'fail', 540], ['error', 'ошибка', 720]].forEach(function (n) {
      nodes.appendChild(h('div', { class: 'gnode st-' + n[0], style: 'left:' + n[2] + 'px;top:8px;width:164px' },
        h('div', { class: 'gname' }, h('i', { class: 'dot' }), 'writer'),
        h('div', { class: 'gcap' }, 'codex · харнес'),
        h('div', { class: 'gsub' }, n[1])));
    });
    var statuses = sec('Статусы',
      'Плашка статуса: фон 200, текст 900, точка 700. Слово всегда рядом с цветом, поэтому различимо и без цвета.',
      row('Запуск', h('div', { class: 'ds-inline' },
        pill('s-running', 'идёт'), pill('s-ok', 'готов'), pill('s-waiting', 'ждёт решения'), pill('s-failed', 'ошибка'),
        pill('s-queued', 'в очереди'), pill('s-aborted', 'отменён'), pill('s-warn', 'request_changes'), pill('s-round', 'раунд 2 из 4'))),
      row('Узел графа', nodes),
      row('Серьёзность замечания', h('div', { class: 'ds-inline' },
        h('span', { class: 'sev sev-blocker' }, 'blocker'), h('span', { class: 'sev sev-major' }, 'major'),
        h('span', { class: 'sev sev-minor' }, 'minor'), h('span', { class: 'sev sev-nit' }, 'nit'))),
      row('Состояние замечания', h('div', { class: 'ds-inline' },
        h('span', { class: 'istate ist-open' }, 'открыто'), h('span', { class: 'istate ist-fixed' }, 'исправлено, ждёт проверки'),
        h('span', { class: 'istate ist-ok' }, 'исправлено'), h('span', { class: 'istate ist-waiting' }, 'спорит'),
        h('span', { class: 'istate ist-escalated' }, 'нужно решение'))));

    /* ---------- типографика ---------- */
    var f = "font-family:var(--font-sans)", m = "font-family:var(--font-mono)";
    var typo = sec('Типографика',
      'Два шрифта, и у каждого своя работа. Geist Sans — всё, что читают. Geist Mono — идентификаторы, код, метаданные и капсложные подписи.',
      h('div', { class: 'ds-box' },
        typeRow('heading-28', '600 · 28/36 · −0,96 px', f + ';font-weight:600;font-size:1.75rem;line-height:2.25rem;letter-spacing:-0.96px', RU),
        typeRow('heading-25', '600 · 25/32 · −0,4 px', f + ';font-weight:600;font-size:1.5625rem;line-height:2rem;letter-spacing:-0.4px', RU),
        typeRow('heading-20', '600 · 20/28 · −0,32 px', f + ';font-weight:600;font-size:1.25rem;line-height:1.75rem;letter-spacing:-0.32px', RU),
        typeRow('heading-17', '600 · 17/25 · −0,28 px', f + ';font-weight:600;font-size:1.0625rem;line-height:1.5625rem;letter-spacing:-0.28px', RU),
        typeRow('label-17', '400 · 17/25', f + ';font-size:1.0625rem;line-height:1.5625rem', RU),
        typeRow('label-17 strong', '500 · 17/25', f + ';font-weight:500;font-size:1.0625rem;line-height:1.5625rem', RU),
        typeRow('label-16', '400 · 16/20', f + ';font-size:1rem;line-height:1.25rem;color:var(--ink-3)', RU),
        typeRow('label-14', '400 · 14/20', f + ';font-size:0.875rem;line-height:1.25rem;color:var(--ink-3)', RU),
        typeRow('copy-17', '400 · 17/25', f + ';font-size:1.0625rem;line-height:1.5625rem', RU),
        typeRow('copy-16', '400 · 16/23 · ink-2', f + ';font-size:1rem;line-height:1.4375rem;color:var(--ink-2)', RU),
        typeRow('label-16-mono', '400 · 16/25', m + ';font-size:1rem;line-height:1.5625rem', 'hz/20261207-1530-sup-123'),
        typeRow('label-14-mono', '400 · 14/20', m + ';font-size:0.875rem;line-height:1.25rem;color:var(--ink-3)', 'runs/20261207-1530-sup-123/rounds/r2'),
        typeRow('copy-16-mono', '400 · 16/23', m + ';font-size:1rem;line-height:1.4375rem', EN),
        typeRow('eyebrow', '500 · 14/20 · caps · 0,06em', m + ';font-weight:500;font-size:0.875rem;line-height:1.25rem;text-transform:uppercase;letter-spacing:0.06em;color:var(--ink-3)', 'Реестр замечаний'),
        typeRow('button-17', '400 · 17/25', f + ';font-size:1.0625rem;line-height:1.5625rem', RU),
        typeRow('числа', 'tabular-nums', f + ";font-size:1.0625rem;line-height:1.5625rem;font-variant-numeric:tabular-nums", '0123456789 · 20:13 · 1\u2009284\u2009000')));

    /* ---------- форма ---------- */
    var shape = sec('Форма',
      'Сетка 4 px. Глубина — волосяная рамка, без теней. Радиус 6 px у карточек, кнопок и полей.',
      row('Отступы', h('div', { class: 'bars' }, [4, 8, 12, 16, 24, 32, 48].map(function (v) {
        return h('div', { style: 'height:' + v + 'px', title: v + 'px' });
      }))),
      row('Радиус', h('div', { class: 'radii' },
        h('div', { style: 'border-radius:2px' }), h('div', { style: 'border-radius:6px' }), h('div', { style: 'border-radius:12px' }), h('div', { style: 'border-radius:9999px' }))),
      row('Рамка и фокус', h('div', { class: 'radii' },
        h('div', { style: 'border-radius:6px;box-shadow:var(--ring);background:var(--surface)' }),
        h('div', { style: 'border-radius:6px;box-shadow:var(--ring-strong);background:var(--surface)' }),
        h('div', { style: 'border-radius:6px;box-shadow:0 0 0 2px var(--focus);background:var(--surface)' }))));

    /* ---------- компоненты ---------- */
    var table = h('table', { class: 'table' },
      h('thead', null, h('tr', null, ['Запуск', 'Статус', 'Раунды'].map(function (x) { return h('th', null, x); }))),
      h('tbody', null,
        h('tr', null, h('td', null, h('span', { class: 'r-id' }, '20261207-1530-sup-123')), h('td', null, pill('s-running', 'идёт')), h('td', null, '2 / 4')),
        h('tr', null, h('td', null, h('span', { class: 'r-id' }, '20261206-1102-sup-98')), h('td', null, pill('s-ok', 'готов')), h('td', null, '3 / 4')),
        h('tr', null, h('td', null, h('span', { class: 'r-id' }, '20261206-1740-vid-2011')), h('td', null, pill('s-waiting', 'ждёт решения')), h('td', null, '4 / 4'))));
    var diff = h('pre', { class: 'code diff' },
      h('span', { class: 'hunk' }, '@@ -84,14 +84,16 @@'), '\n',
      h('span', { class: 'del' }, '-    for tid in ticket_ids:'), '\n',
      h('span', { class: 'add' }, '+    stmt = select(TicketTag.ticket_id)'), '\n',
      '     return result');
    var components = sec('Компоненты', null,
      row('Кнопки', h('div', { class: 'ds-inline' },
        h('button', { class: 'btn btn-primary', type: 'button' }, 'Продолжить'),
        h('button', { class: 'btn', type: 'button' }, 'Заметка писарю'),
        h('button', { class: 'btn btn-ghost', type: 'button' }, 'Открыть worktree'),
        h('button', { class: 'btn btn-danger', type: 'button' }, 'Стоп'),
        h('button', { class: 'btn btn-ghost danger', type: 'button' }, 'Отменить'),
        h('button', { class: 'btn btn-mini', type: 'button' }, 'копировать'))),
      row('Табы', h('div', { class: 'ds-box', style: 'padding:0 12px;gap:0' }, h('div', { class: 'tabs' },
        h('button', { class: 'tab on', type: 'button' }, 'Лента'), h('button', { class: 'tab', type: 'button' }, 'Промпт'),
        h('button', { class: 'tab', type: 'button' }, 'Результат'), h('button', { class: 'tab', type: 'button' }, 'Лог')))),
      row('Поля', h('div', { class: 'ds-box' },
        h('input', { placeholder: 'Репозиторий' }),
        h('textarea', { rows: 2, placeholder: 'Заметка писарю' }))),
      row('Таблица', h('div', { class: 'ds-box', style: 'padding:0' }, table)),
      row('Нужно решение', h('div', { class: 'decision d-escalated' },
        h('div', { class: 'd-head' }, h('b', null, 'Нужно решение'), h('span', { class: 'd-title' }, 'Спор не разрешился')),
        h('p', null, 'review.opencode дважды не согласился с отказом писаря.'))),
      row('Код и дифф', diff),
      row('Лента событий', h('div', { class: 'ds-box' }, h('div', { class: 'feed', style: 'max-height:none' },
        h('div', { class: 'fev k-start' }, h('span', { class: 'ftag' }, 'запуск'), h('span', { class: 'mono small muted' }, 'codex · сессия 0199a6f2')),
        h('div', { class: 'fev k-message' }, h('span', { class: 'favatar' }), h('div', { class: 'fbubble' }, 'N+1 исправлен: теги забираются одним запросом.')),
        h('div', { class: 'fev k-tool st-ok' }, h('span', { class: 'ficon' }), h('span', { class: 'ftool' }, 'read'), h('span', { class: 'ftitle' }, 'api/tags_service.py · 60–110'), h('span', { class: 'fms' }, '310 мс')),
        h('div', { class: 'fev k-tool st-running' }, h('span', { class: 'ficon' }), h('span', { class: 'ftool' }, 'shell'), h('span', { class: 'ftitle' }, 'pytest tests/test_tickets.py -q')),
        h('div', { class: 'fev k-tool st-error' }, h('span', { class: 'ficon' }), h('span', { class: 'ftool' }, 'shell'), h('span', { class: 'ftitle' }, 'make check'), h('span', { class: 'fms' }, '18,0 с')),
        h('div', { class: 'fev k-edit' }, h('span', { class: 'ficon' }), h('span', { class: 'fchip' }, 'api/tags_service.py'), h('span', { class: 'plus' }, '+9'), h('span', { class: 'minus' }, '−7')),
        h('div', { class: 'fev k-usage' }, 'токены за ход · вход 84 100 · выход 5 210 · кэш 76 000')))),
      row('Числа', h('div', { class: 'stat-row' },
        h('section', { class: 'panel stat' }, h('span', { class: 'num' }, '27'), h('span', { class: 'lbl' }, 'запусков')),
        h('section', { class: 'panel stat' }, h('span', { class: 'num' }, '2,4'), h('span', { class: 'lbl' }, 'раунда в среднем')))));

    /* ---------- правила ---------- */
    var rules = sec('Правила', null, h('ol', { class: 'ds-note', style: 'padding-left:20px;margin:0;display:flex;flex-direction:column;gap:6px' }, [
      'Минимальный текст — 14 px.',
      'Текст для чтения — ink, ink-2 или ink-3. ink-disabled — только плейсхолдеры и отключённое.',
      'Цвет — только сигнал: статусы и серьёзность замечаний. Остальное монохром.',
      'Одна капсложная подпись на блок, всегда Geist Mono.',
      'Гротеск — для чтения, моно — для идентификаторов, кода и метаданных.',
      'Глубина — волосяная рамка. Без теней, без цветных заливок у карточек.',
      'Радиус 6 px у карточек, кнопок и полей. 9999 px — только плашки статуса.',
      'Фокус — синее кольцо 2 px.'
    ].map(function (t) { return h('li', null, t); })));

    append(root, neutral, hues, roles, statuses, typo, shape, components, rules);
  }

  render();
  var theme = document.getElementById('theme');
  if (theme) theme.addEventListener('click', function () { setTimeout(render, 0); });
})();
