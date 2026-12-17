// Данные макета hz. Классический скрипт, не модуль: так работает с file://.
//
// Модель: терминал — разговор, веб — состояние. Главная показывает, что ждёт тебя;
// страница задачи — что происходит; страница «Терминал» — записи пути.
window.HZ = (function () {
  'use strict';

  // ===== время =====
  var BASE_MS = Date.UTC(2026, 11, 8, 9, 15, 0); // 12:15 +03:00 — старт задачи SUP-123

  function pad(n) { return (n < 10 ? '0' : '') + n; }
  function wall(sec) {
    var t = new Date(BASE_MS + sec * 1000);
    return '2026-12-08T' + pad(t.getUTCHours()) + ':' + pad(t.getUTCMinutes()) + ':' + pad(t.getUTCSeconds()) + '+03:00';
  }
  function clock(sec) {
    var t = new Date(BASE_MS + sec * 1000);
    return pad(t.getUTCHours()) + ':' + pad(t.getUTCMinutes());
  }

  // ===== строители событий (общий формат из docs/04-events.md) =====
  function msg(t, text) { return ['message', t, { text: text }]; }
  function note(t, text) { return ['note', t, { text: text }]; }
  function tool(t, id, kind, title, ms, detail) {
    return ['tool', t, { id: id, tool: kind, title: title, status: 'ok', ms: ms, detail: detail }];
  }
  function edit(t, file, add, del) { return ['edit', t, { file: file, add: add, del: del }]; }
  function usage(t, i, o, c) { return ['usage', t, { input: i, output: o, cached: c }]; }
  function fin(t, sec, ok) { return ['done', t, { ok: ok !== false, ms: sec * 1000 }]; }

  function ev(node, round, start, list) {
    return list.map(function (e, i) {
      var out = { seq: i + 1, ts: wall(start + e[1]), node: node, round: round, kind: e[0] };
      var f = e[2] || {};
      Object.keys(f).forEach(function (k) { out[k] = f[k]; });
      return out;
    });
  }

  function ex(node, round, attempt, start, durSec, events, result, prompt, raw) {
    return {
      round: round, attempt: attempt, status: 'ok', start: start, durMs: durSec * 1000,
      events: ev(node, round, start, events), result: result, prompt: prompt, raw: raw, meta: { exitCode: 0 }
    };
  }

  // ===== идентификаторы и тексты =====
  var RUN_ID = '20261208-1215-sup-123';
  var SID_W = '00000004-0000-7000-8000-000000000004';
  var SID_RC = '00000003-0000-7000-8000-000000000003';
  var SID_RO = 'ses_01HZxK3mQp9vT2wL8nR4cD7eB6a';

  var TASK = 'В supporter-api таймаутит GET /v2/tickets при фильтре по тегу. SUP-123';
  var TICKET_DESCRIPTION = 'На проектах с 2 000 тегов запрос завершается ошибкой 504 через 30 секунд. Целевое время ответа — до 500 мс.';
  var FULL_TASK = [
    'SUP-123 · Поддержка · баг · высокий',
    '',
    'После включения фильтра по тегам GET /v2/tickets стал отдавать 504 по таймауту.',
    '',
    'Шаги воспроизведения:',
    '1. Взять проект, в котором больше 2 000 тегов.',
    '2. Открыть список тикетов с фильтром по любому тегу: GET /v2/tickets?tag=europe.',
    '',
    'Фактический результат: 504 через 30 секунд.',
    'Ожидаемый результат: ответ меньше 500 мс.',
    '',
    'Из мониторинга: p95 по ручке вырос с 420 мс до 29,8 с. Трейс показывает тысячи запросов к tags за один вызов.',
    '',
    'Критерии приёмки (пакет задачи):',
    '1. Ручка отвечает быстрее 500 мс на проекте с 2 000 тегов — cmd: python repro_sup123.py --p95 500',
    '2. Пустой тег возвращает пустой список — test: tests/test_tickets.py::test_empty_tag',
    'Границы изменения: api/tickets/**, api/tags_service.py, tests/test_tickets.py, migrations/'
  ].join('\n');

  var CRITERIA = {
    items: [
      { text: 'Ручка отвечает быстрее 500 мс на проекте с 2 000 тегов', proof: 'cmd: python repro_sup123.py --p95 500' },
      { text: 'Пустой тег возвращает пустой список', proof: 'test: tests/test_tickets.py::test_empty_tag' }
    ],
    scope: 'api/tickets/**, api/tags_service.py, tests/test_tickets.py, migrations/'
  };

  var MR = { iid: 412, url: 'https://gitlab.example.ru/support/supporter-api/-/merge_requests/412' };

  // ===== промпты =====
  var SKILL_WRITER = [
    '# Скилл hz-writer',
    'Ты — writer. Заметка пользователя имеет наивысший приоритет.',
    'По каждому блокирующему замечанию: исправить или отклонить с причиной. Отклонять, если замечание ломает совместимость, выходит за рамки задачи или построено на неверном чтении кода.',
    'Непрошеные изменения с риском unsafe — убрать или обосновать заново.',
    'Если не хватает контекста и угадывать нельзя — закончи ход вопросом, а не отчётом.',
    'Ответ — только JSON по схеме.'
  ].join('\n');

  var SKILL_REVIEWER = [
    '# Скилл hz-reviewer',
    'Ты — независимый reviewer. Видишь задачу, дифф и репозиторий. Ничего не правишь.',
    'Порядок: понять задачу → прочитать дифф целиком → перечислить изменения поведения → проверить затронутые места → вынести вердикт.',
    'Каждое изменение поведения получает основание: task, fix или none. Непрошеное изменение — всегда замечание с kind: unasked.',
    'Серьёзность: blocker — баг, регрессия, потеря данных, дыра в безопасности; major — вероятный баг или заметное нарушение соглашений; minor — стоит поправить; nit — стиль.',
    'Блокируют только blocker и major. Если дан список прежних замечаний — по каждому дай статус.',
    'Ответ — только JSON по схеме. Не более 10 замечаний, сначала важные.'
  ].join('\n');

  var FOCUS = {
    'review.codex': 'корректность — баги, регрессии, крайние случаи',
    'review.opencode': 'устройство кода — архитектура, соглашения проекта, консистентность данных, перф'
  };

  var DIR = 'runs/' + RUN_ID;

  function writerPrompt(round, attempt) {
    var files = round === 1 && attempt === 1
      ? '- task: ' + DIR + '/task.md'
      : round === 1
        ? '- task: ' + DIR + '/task.md\n- gate_log: ' + DIR + '/nodes/gate/r1/attempt-1.log'
        : '- task: ' + DIR + '/task.md\n' +
          '- reviews: ' + DIR + '/rounds/r' + round + '/reviews.md — оба вердикта целиком\n' +
          '- blocking: ' + DIR + '/rounds/r' + round + '/blocking.md — блокирующие открытые замечания\n' +
          '- ledger: ' + DIR + '/rounds/r' + round + '/ledger.md — прежние замечания с твоими ответами';
    return [
      SKILL_WRITER, '',
      '# Задача', TASK, '',
      '# Автономный ход · круг ' + round + (attempt > 1 ? ', повтор после упавшего гейта' : ''),
      'Ветка hz/' + RUN_ID + ' в worktree ~/.local/state/hz/worktrees/' + RUN_ID, '',
      '# Файлы', files, '',
      '# Схема ответа',
      '{ summary: string, ready: boolean, fixes: [{ id, what }], declined: [{ id, reason }] }',
      'или, если не хватает контекста: { question: { text, options: [2–5 строк] } }'
    ].join('\n');
  }

  function reviewPrompt(node, round) {
    return [
      SKILL_REVIEWER, '',
      '# Узел: ' + node + ', круг ' + round,
      'Фокус: ' + FOCUS[node], '',
      '# Файлы',
      '- task: ' + DIR + '/task.md',
      '- diff: ' + DIR + '/rounds/r' + round + '/diff.patch',
      '- delta: ' + DIR + '/rounds/r' + round + '/delta.patch' + (round > 1 ? '' : ' (пусто: первый круг)'),
      '- ledger: ' + DIR + '/rounds/r' + round + '/ledger.md' + (round > 1 ? '' : ' (пусто: первый круг)'), '',
      '# Схема ответа',
      '{ verdict, summary, changes: [{ what, basis: task|fix|none, risk, why }],',
      '  previous: [{ id, status, comment }],',
      '  issues: [{ kind: bug|unasked|convention, severity, file, line, title, rationale, suggested_fix }] }'
    ].join('\n');
  }

  // ===== сырой вывод =====
  // Родные потоки codex exec --json и opencode run --format json.
  // Форма событий снята в спайке адаптеров, docs/08-spike-adapters.md; примеры сокращены.
  function rawCodex(thread) {
    return [
      '{"type":"thread.started","thread_id":"' + thread + '"}',
      '{"type":"turn.started"}',
      '{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"Разберусь, как устроен фильтр по тегам."}}',
      '{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"/bin/zsh -lc \\"grep -n tags api/\\"","aggregated_output":"","exit_code":null,"status":"in_progress"}}',
      '{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"/bin/zsh -lc \\"grep -n tags api/\\"","aggregated_output":"api/tickets.py:240:    tags = …","exit_code":0,"status":"completed"}}',
      '{"type":"turn.completed","usage":{"input_tokens":48210,"cached_input_tokens":40100,"cache_write_input_tokens":0,"output_tokens":3120,"reasoning_output_tokens":0}}',
      '… (сокращено)'
    ].join('\n');
  }

  function rawOpenCode(session) {
    return [
      '{"type":"step_start","timestamp":1796729062215,"sessionID":"' + session + '","part":{"id":"prt_25565c34","type":"step-start","messageID":"msg_25565bb2"}}',
      '{"type":"tool_use","timestamp":1796729062550,"sessionID":"' + session + '","part":{"partID":"prt_25565c35","type":"tool","id":"call_18feb95b","tool":"read","state":{"status":"completed","input":{"path":"api/sync.py"},"output":"Read file api/sync.py, lines 1-41\\n…","title":"read","time":{"start":1796729062227,"end":1796729062550}}}}',
      '{"type":"text","timestamp":1796729066380,"sessionID":"' + session + '","part":{"id":"prt_25565d36","type":"text","text":"Индекс в порядке. Спорно: обновление тегов без транзакции."}}',
      '{"type":"step_finish","timestamp":1796729062609,"sessionID":"' + session + '","part":{"id":"prt_25565c4d","type":"step-finish","reason":"stop","cost":0,"tokens":{"input":987,"output":3,"reasoning":186,"cache":{"read":8960,"write":0}}}}',
      '… (сокращено)'
    ].join('\n');
  }

  // ===== writer: автономные ходы =====
  function writerEvents(round, attempt, items, dur, tok) {
    var files = round === 1 && attempt === 1 ? 'task' : round === 1 ? 'task, gate_log' : 'task, reviews, blocking, ledger';
    return [].concat(
      [['start', 0, { harness: 'codex', model: 'по умолчанию', session_id: SID_W }], note(1, 'Скилл hz-writer вставлен в промпт · файлы: ' + files)],
      items,
      [usage(dur - 30, tok[0], tok[1], tok[2]), fin(dur, dur)]
    );
  }

  var W12 = ex('writer', 1, 2, 400, 65, writerEvents(1, 2, [
    msg(3, 'Линтер ругается на неиспользованный импорт — уберу.'),
    edit(22, 'api/tags_service.py', 0, 1)
  ], 65, [51200, 260, 48000]), {
    summary: 'Убрал неиспользованный импорт, найденный линтером.', ready: false, fixes: [], declined: []
  }, writerPrompt(1, 2), rawCodex(SID_W));

  var W2 = ex('writer', 2, 1, 740, 242, writerEvents(2, 1, [
    msg(4, 'Читаю оба ревью. Блокирующее одно — N+1. Транзакцию в sync_tags считаю лишней, объясню почему.'),
    tool(9, 't1', 'read', DIR + '/rounds/r2/reviews.md', 240),
    tool(13, 't2', 'read', 'api/tags_service.py · 70–110', 310),
    msg(40, 'Заменю цикл одним запросом с JOIN по ticket_id.'),
    edit(88, 'api/tags_service.py', 9, 7),
    edit(120, 'tests/test_tickets.py', 31, 0),
    tool(160, 't3', 'shell', 'pytest tests/test_tickets.py -q', 3980, '................                                                   [100%]\n16 passed in 3.87s')
  ], 242, [84100, 5210, 76000]), {
    summary: 'Убрал N+1: теги забираю одним запросом через JOIN. Добавил тест на пустой тег. Транзакцию в sync_tags не добавлял.',
    ready: false,
    assumptions: [
      'Индекс из миграции 0131 покрывает запрос по tag — новый не добавлял.',
      'Кэш тегов при удалении не трогал: его перезаписывает sync_tags целиком.'
    ],
    fixes: [
      { id: 'review.codex-r1-1', what: 'JOIN в выборке тегов, один запрос вместо запроса на тикет' },
      { id: 'review.codex-r1-2', what: 'тест test_empty_tag' }
    ],
    declined: [
      { id: 'review.opencode-r1-1', reason: 'sync_tags вызывается только из очереди с ретраями: при ошибке задача перезапускается целиком и доводит теги до конца. Транзакция — вне рамки задачи.' },
      { id: 'review.opencode-r2-1', reason: 'Кэш перезаписывается sync_tags целиком, в том числе удалённые теги. Отдельная инвалидация не нужна.' }
    ]
  }, writerPrompt(2, 1), rawCodex(SID_W));

  var W3 = ex('writer', 3, 1, 1260, 108, writerEvents(3, 1, [
    msg(3, 'Осталось одно minor — добавлю параметризованный тест на несколько тегов.'),
    edit(28, 'tests/test_tickets.py', 24, 0),
    tool(60, 't1', 'shell', 'pytest tests/test_tickets.py -q', 3610, '....................                                               [100%]\n20 passed in 3.51s')
  ], 108, [92300, 4100, 84000]), {
    summary: 'Добавил тест на несколько тегов. По транзакции остаюсь при своём.',
    ready: true,
    assumptions: [],
    fixes: [{ id: 'review.codex-r2-1', what: 'параметризованный тест на 2 и 5 тегов' }],
    declined: [
      { id: 'review.opencode-r1-1', reason: 'Читатели ходят через кэш тегов, который обновляется после завершения sync_tags. Смесь видна только самому воркеру в момент обработки.' },
      { id: 'review.opencode-r2-1', reason: 'Остаюсь при своём: sync_tags перезаписывает кэш целиком.' }
    ]
  }, writerPrompt(3, 1), rawCodex(SID_W));

  var DIFF_R2 = [
    '--- a/api/tags_service.py',
    '+++ b/api/tags_service.py',
    '@@ -84,14 +84,16 @@ def filter_tickets_by_tag(db, ticket_ids, tag):',
    '-    result = []',
    '-    for tid in ticket_ids:',
    '-        tags = db.execute(select(Tag.name).where(Tag.ticket_id == tid)).scalars().all()',
    '-        if tag in tags:',
    '-            result.append(tid)',
    '-    return result',
    '+    stmt = (',
    '+        select(TicketTag.ticket_id)',
    '+        .join(Tag, Tag.id == TicketTag.tag_id)',
    '+        .where(Tag.name == tag, TicketTag.ticket_id.in_(ticket_ids))',
    '+    )',
    '+    return [row[0] for row in db.execute(stmt)]',
    '+@pytest.mark.parametrize("tag", ["", "   "])',
    '+def test_empty_tag(client, tag):',
    '+    resp = client.get("/v2/tickets", params={"tag": tag})',
    '+    assert resp.json["items"] == []'
  ].join('\n');
  W2.diff = DIFF_R2;
  W3.diff = [
    '--- a/tests/test_tickets.py',
    '+++ b/tests/test_tickets.py',
    '@@ -150,3 +150,27 @@ def test_empty_tag(client, tag):',
    '+@pytest.mark.parametrize("count", [2, 5])',
    '+def test_filter_by_many_tags(client, count):',
    '+    ticket = make_ticket_with_tags(count)',
    '+    resp = client.get("/v2/tickets", params={"tags": [t.name for t in ticket.tags]})',
    '+    assert resp.json["items"][0]["id"] == ticket.id'
  ].join('\n');

  // ===== гейт =====
  var CHECK_OK = [
    'ruff check api tests            ok',
    'mypy api                        ok',
    'pytest -q                       148 passed in 41.2s'
  ].join('\n');

  function gateRound(round, attempt, start, dur, pass, output) {
    var g = ex('gate', round, attempt, start, dur, [], { pass: pass, command: 'make check', output: output },
      'uses: команда · run: make check · timeout: 10m', '');
    g.events = ev('gate', round, start, [
      ['start', 0, { argv: 'make check' }],
      ['tool', 0, { id: 't1', tool: 'shell', title: 'make check', status: pass ? 'ok' : 'error', ms: dur * 1000, detail: output }],
      fin(dur, dur, pass)
    ]);
    g.raw = '$ make check\n' + output + '\n[process exited with code ' + (pass ? 0 : 2) + ']';
    g.meta.exitCode = pass ? 0 : 2;
    return g;
  }

  var G11 = gateRound(1, 1, 375, 18, false, [
    'ruff check api tests',
    'api/tags_service.py:12:1: F401 `sqlalchemy.orm` imported but unused',
    'Found 1 error.',
    'make: *** [lint] Error 1'
  ].join('\n'));
  var G12 = gateRound(1, 2, 470, 41, true, CHECK_OK);
  var G2 = gateRound(2, 1, 990, 44, true, CHECK_OK.replace('41.2', '43.8'));
  var G3 = gateRound(3, 1, 1375, 39, true, CHECK_OK.replace('148', '156').replace('41.2', '38.9'));

  // ===== reviewer =====
  function reviewEx(node, harness, round, start, dur, sid, items, tok, result, raw) {
    var r = ex(node, round, 1, start, dur, [], result, reviewPrompt(node, round), raw);
    r.events = ev(node, round, start, [
      ['start', 0, { harness: harness, model: 'по умолчанию', session_id: sid }],
      note(1, 'Скилл hz-reviewer вставлен в промпт · файлы: task, diff' + (round > 1 ? ', delta, ledger' : '')),
      tool(3, 't1', 'read', DIR + '/rounds/r' + round + '/diff.patch · ' + (round === 1 ? 214 : 96 + round) + ' строк', 260)
    ].concat(items, [usage(dur - 25, tok[0], tok[1], tok[2]), fin(dur, dur)]));
    return r;
  }

  var RC1 = reviewEx('review.codex', 'codex', 1, 520, 190, SID_RC, [
    tool(12, 't2', 'read', 'api/tags_service.py · 60–110', 350),
    tool(20, 't3', 'read', 'api/tickets.py · 240–310', 300),
    msg(31, 'Индекс поможет, но запрос тегов в цикле остался — на каждом тикете.'),
    tool(60, 't4', 'search', 'grep -n "get_ticket_tags" api/', 210)
  ], [61000, 2900, 52000], {
    verdict: 'request_changes',
    summary: 'Индекс не решает проблему: запрос тегов остаётся в цикле по тикетам.',
    changes: [
      { what: 'Индекс на tags.name', basis: 'task', risk: 'safe' },
      { what: 'Фильтр тегов переписан', basis: 'task' },
      { what: 'Импорт sqlalchemy.orm убран', basis: 'fix' }
    ],
    previous: [],
    issues: [
      {
        id: 'review.codex-r1-1', kind: 'bug', severity: 'blocker', file: 'api/tags_service.py', line: 88,
        title: 'N+1: теги запрашиваются отдельно для каждого тикета',
        rationale: 'get_ticket_tags вызывается в цикле по тикетам. На 5 000 тегов ручка уходит в таймаут — это и есть причина из задачи.',
        suggested_fix: 'Забрать теги одним запросом с JOIN по ticket_id.'
      },
      {
        id: 'review.codex-r1-2', kind: 'convention', severity: 'minor', file: 'tests/test_tickets.py', line: null,
        title: 'Нет теста на пустой тег',
        rationale: 'Пустой tag сейчас даёт полный список — стоит зафиксировать тестом.',
        suggested_fix: 'Параметризованный тест на "" и пробелы.'
      }
    ]
  }, rawCodex(SID_RC));

  var RO1 = reviewEx('review.opencode', 'opencode', 1, 520, 160, SID_RO, [
    tool(10, 't2', 'read', 'api/sync.py', 330),
    tool(18, 't3', 'read', 'api/queue.py · 40–80', 290),
    msg(29, 'sync_tags вызывается из очереди, транзакции нет.'),
    tool(50, 't4', 'read', 'api/tickets.py · 125–140', 180)
  ], [54800, 2400, 47000], {
    verdict: 'request_changes',
    summary: 'Индекс в порядке. Спорно: обновление тегов без транзакции.',
    changes: [
      { what: 'Индекс на tags.name', basis: 'task', risk: 'safe' },
      { what: 'Обновление тегов осталось без транзакции', basis: 'none', risk: 'unknown' }
    ],
    previous: [],
    issues: [
      {
        id: 'review.opencode-r1-1', kind: 'unasked', severity: 'blocker', file: 'api/sync.py', line: 41,
        title: 'sync_tags обновляет теги без транзакции',
        rationale: 'При ошибке посередине часть тегов обновлена, часть нет. Читатели видят смесь до следующего запуска.',
        suggested_fix: 'Обернуть обновление в транзакцию.'
      },
      {
        id: 'review.opencode-r1-2', kind: 'convention', severity: 'nit', file: 'api/tickets.py', line: 133,
        title: 'Имя d у словаря с фильтрами',
        rationale: 'Однобуквенное имя скрывает смысл.',
        suggested_fix: 'Переименовать в filters.'
      },
      {
        id: 'review.opencode-r2-1', kind: 'bug', severity: 'major', file: 'api/tag_cache.py', line: 77,
        title: 'Кэш тегов не чистится при удалении тега',
        rationale: 'При удалении тега записи остаются в кэше до следующего sync_tags.',
        suggested_fix: 'Инвалидировать запись тега при удалении.'
      }
    ]
  }, rawOpenCode(SID_RO));

  var RO2 = reviewEx('review.opencode', 'opencode', 2, 1045, 171, SID_RO + '2', [
    tool(8, 't2', 'read', DIR + '/rounds/r2/delta.patch · 58 строк', 220),
    tool(15, 't3', 'read', 'api/tags_service.py · 80–100', 300),
    msg(26, 'N+1 исправлен. По транзакции остаюсь при своём.'),
    tool(40, 't4', 'read', 'api/queue.py · 40–80', 250)
  ], [73600, 1900, 63000], {
    verdict: 'request_changes',
    summary: 'N+1 исправлен. По транзакции остаюсь при своём.',
    changes: [
      { what: 'JOIN в выборке тегов', basis: 'fix', risk: 'safe' },
      { what: 'Тест на пустой тег', basis: 'fix', risk: 'safe' },
      { what: 'Обновление тегов осталось без транзакции', basis: 'none', risk: 'unknown' }
    ],
    previous: [
      { id: 'review.opencode-r1-1', status: 'still_disputed', comment: 'Ретраи перезапускают задачу целиком, но частично обновлённые теги остаются до перезапуска — читатели видят смесь.' },
      { id: 'review.opencode-r1-2', status: 'still_open', comment: 'Не исправлено, не блокирует.' },
      { id: 'review.opencode-r2-1', status: 'still_disputed', comment: 'Удалённый тег остаётся в кэше до следующей синхронизации — часами.' }
    ],
    issues: []
  }, rawOpenCode(SID_RO + '2'));

  var RC2_MID = [
    tool(12, 't3', 'read', 'api/tags_service.py · 60–110', 310),
    msg(20, 'N+1 исправлен: теги забираются одним запросом. Тест на пустой тег есть.'),
    tool(34, 't4', 'read', 'tests/test_tickets.py · 110–160', 240),
    tool(52, 't5', 'search', 'grep -n "tags=" api/tickets.py', 180),
    msg(61, 'Для нескольких тегов теста нет — отмечу как minor.'),
    tool(95, 't6', 'read', 'tests/conftest.py · 1–40', 210)
  ];
  var RC2_RESULT = {
    verdict: 'request_changes',
    summary: 'Оба замечания закрыты. Одно новое, minor.',
    changes: [
      { what: 'JOIN в выборке тегов', basis: 'fix', risk: 'safe' },
      { what: 'Тест на пустой тег', basis: 'fix', risk: 'safe' },
      { what: 'Docstring filter_tickets_by_tag переписан', basis: 'none', risk: 'safe', why: 'Только комментарий' }
    ],
    previous: [
      { id: 'review.codex-r1-1', status: 'fixed', comment: 'JOIN на месте, запрос один.' },
      { id: 'review.codex-r1-2', status: 'fixed', comment: 'Тест добавлен.' }
    ],
    issues: [
      {
        id: 'review.codex-r2-1', kind: 'convention', severity: 'minor', file: 'tests/test_tickets.py', line: null,
        title: 'Нет теста на несколько тегов',
        rationale: 'JOIN с in_() стоит проверить на списке из нескольких тегов.',
        suggested_fix: 'Параметризованный тест на 2 и 5 тегов.'
      }
    ]
  };
  var RC2 = reviewEx('review.codex', 'codex', 2, 1045, 178, SID_RC + '2', RC2_MID, [81200, 3100, 70000], RC2_RESULT, rawCodex(SID_RC + '2'));

  // Работающий вид круга 2: первые события показаны сразу, остальные приходят по таймеру.
  var RC2_LIVE_HEAD = ev('review.codex', 2, 1045, [
    ['start', 0, { harness: 'codex', model: 'по умолчанию', session_id: SID_RC + '2' }],
    note(1, 'Скилл hz-reviewer вставлен в промпт · файлы: task, diff, delta, ledger'),
    tool(3, 't1', 'read', DIR + '/rounds/r2/diff.patch · 98 строк', 260),
    tool(8, 't2', 'read', DIR + '/rounds/r2/delta.patch · 58 строк', 220),
    msg(13, 'Смотрю, что изменилось с прошлого круга.')
  ]);
  var RC2_LIVE_PENDING = ev('review.codex', 2, 1045, [
    ['tool', 20, { id: 't3', tool: 'read', title: 'api/tags_service.py · 60–110', status: 'running' }],
    ['tool', 21, { id: 't3', tool: 'read', title: 'api/tags_service.py · 60–110', status: 'ok', ms: 310 }],
    msg(22, 'N+1 исправлен: теги забираются одним запросом. Тест на пустой тег есть.'),
    ['tool', 30, { id: 't4', tool: 'read', title: 'tests/test_tickets.py · 110–160', status: 'running' }],
    ['tool', 31, { id: 't4', tool: 'read', title: 'tests/test_tickets.py · 110–160', status: 'ok', ms: 240 }],
    ['tool', 40, { id: 't5', tool: 'search', title: 'grep -n "tags=" api/tickets.py', status: 'running' }],
    ['tool', 41, { id: 't5', tool: 'search', title: 'grep -n "tags=" api/tickets.py', status: 'ok', ms: 180 }],
    msg(42, 'Для нескольких тегов теста нет — отмечу как minor.'),
    ['tool', 50, { id: 't6', tool: 'read', title: 'tests/conftest.py · 1–40', status: 'running' }]
  ]).map(function (e, i) { e.seq = RC2_LIVE_HEAD.length + i + 1; return e; });

  var RC2_RUN = {
    round: 2, attempt: 1, status: 'running', start: 1045, durMs: null,
    events: RC2_LIVE_HEAD, result: null, prompt: reviewPrompt('review.codex', 2), raw: rawCodex(SID_RC + '2'),
    meta: { exitCode: null }, live: { pending: RC2_LIVE_PENDING, everyMs: 1300 }
  };

  var RC3 = reviewEx('review.codex', 'codex', 3, 1425, 72, SID_RC + '3', [
    tool(10, 't2', 'read', DIR + '/rounds/r3/delta.patch · 27 строк', 200),
    tool(16, 't3', 'read', 'tests/test_tickets.py · 118–165', 230),
    msg(24, 'Тест на несколько тегов добавлен. Замечаний больше нет.')
  ], [96400, 1200, 88000], {
    verdict: 'approve',
    summary: 'Замечаний нет.',
    changes: [{ what: 'Тест на несколько тегов', basis: 'fix', risk: 'safe' }],
    previous: [{ id: 'review.codex-r2-1', status: 'fixed', comment: 'Тест добавлен.' }],
    issues: []
  }, rawCodex(SID_RC + '3'));

  function ro3(accepted) {
    return reviewEx('review.opencode', 'opencode', 3, 1425, 125, SID_RO + '3', [
      tool(9, 't2', 'read', DIR + '/rounds/r3/delta.patch · 27 строк', 210),
      tool(16, 't3', 'read', 'api/sync.py · 30–60', 280),
      msg(28, accepted ? 'Понял про кэш и ретраи — ок.' : 'Остаюсь при своём: без транзакции читатели видят смесь.')
    ], [87100, 1600, 74000], {
      verdict: accepted ? 'approve' : 'request_changes',
      summary: accepted ? 'Объяснение по транзакции принято.' : 'Спор по транзакции остаётся.',
      changes: [{ what: 'Тест на несколько тегов', basis: 'fix', risk: 'safe' }],
      previous: [
        {
          id: 'review.opencode-r1-1',
          status: accepted ? 'explanation_accepted' : 'still_disputed',
          comment: accepted
            ? 'Понял: очередь перезапускает задачу целиком, читатели идут через кэш.'
            : 'Частичное обновление видно читателям — считаю блокером.'
        },
        { id: 'review.opencode-r1-2', status: 'still_open', comment: 'Не исправлено, не блокирует.' },
        { id: 'review.opencode-r2-1', status: 'still_disputed', comment: 'Часы устаревших тегов в кэше — считаю багом.' }
      ],
      issues: []
    }, rawOpenCode(SID_RO + '3'));
  }
  var RO3_B = ro3(false);
  var RO3_C = ro3(true);

  // ===== триаж =====
  function triageEx(round, start, decision, outcome, blocking) {
    var t = ex('triage', round, 1, start, 0.2, [], { decision: decision, outcome: outcome, blocking: blocking },
      'Узел не вызывает модель. Настройки: blocking = [blocker, major], max_rounds = 4.', '');
    t.events = ev('triage', round, start, [
      ['start', 0, { argv: 'triage (встроенный узел, модель не вызывается)' }],
      note(0.1, 'Обновлён реестр замечаний по вердиктам круга ' + round),
      fin(0.2, 0.2)
    ]);
    return t;
  }
  var T1 = triageEx(1, 715, 'continue', null, ['review.codex-r1-1', 'review.opencode-r1-1']);
  var T2 = triageEx(2, 1235, 'continue', null, ['review.opencode-r1-1', 'review.opencode-r2-1']);
  var T3_B = triageEx(3, 1660, 'done', 'escalated', []);
  var T3_C = triageEx(3, 1660, 'done', 'converged', []);

  var PUBLISH = (function () {
    var p = ex('publish', null, 1, 1668, 27, [], {
      mr: MR, title: 'Draft: SUP-123: один запрос тегов вместо N+1 в фильтре /v2/tickets'
    }, 'uses: gitlab.push_and_open_mr · draft: true', '');
    p.events = ev('publish', null, 1668, [
      ['start', 0, { argv: 'git push -u origin hz/' + RUN_ID + ' && POST /projects/support%2Fsupporter-api/merge_requests' }],
      ['tool', 2, { id: 't1', tool: 'shell', title: 'git push -u origin hz/' + RUN_ID, status: 'ok', ms: 1900 }],
      ['tool', 5, { id: 't2', tool: 'web', title: 'POST merge_requests', status: 'ok', ms: 410, detail: '201 Created · !412' }],
      fin(27, 27)
    ]);
    return p;
  })();

  // ===== реестр замечаний =====
  function issue(id, by, kind, severity, file, line, title, history, rationale) {
    return { id: id, by: by, kind: kind, severity: severity, file: file, line: line, title: title, history: history, rationale: rationale };
  }

  var LEDGER_A = [
    issue('review.codex-r1-1', 'review.codex', 'bug', 'blocker', 'api/tags_service.py', 88, 'N+1: теги запрашиваются отдельно для каждого тикета', [
      [1, 'open', 'поднято'], [2, 'fixed', 'JOIN в списке тегов, запрос один']
    ], 'get_ticket_tags вызывается в цикле по тикетам. На 5 000 тегов ручка уходит в таймаут.'),
    issue('review.codex-r1-2', 'review.codex', 'convention', 'minor', 'tests/test_tickets.py', null, 'Нет теста на пустой тег', [
      [1, 'open', 'поднято'], [2, 'fixed', 'тест test_empty_tag']
    ], 'Пустой tag сейчас даёт полный список.'),
    issue('review.opencode-r1-1', 'review.opencode', 'unasked', 'blocker', 'api/sync.py', 41, 'sync_tags обновляет теги без транзакции', [
      [1, 'open', 'поднято'],
      [2, 'declined', 'Транзакция — вне рамок задачи: очередь с ретраями доводит теги до конца.'],
      [2, 'disputed', 'Частично обновлённые теги остаются до перезапуска — читатели видят смесь.']
    ], 'При ошибке посередине часть тегов обновлена, часть нет.'),
    issue('review.opencode-r1-2', 'review.opencode', 'convention', 'nit', 'api/tickets.py', 133, 'Имя d у словаря с фильтрами', [
      [1, 'open', 'поднято'], [2, 'open', 'снова открыто']
    ], 'Однобуквенное имя скрывает смысл.'),
    issue('review.opencode-r2-1', 'review.opencode', 'bug', 'major', 'api/tag_cache.py', 77, 'Кэш тегов не чистится при удалении тега', [
      [1, 'open', 'поднято'],
      [2, 'declined', 'Кэш перезаписывается sync_tags целиком, в том числе удалённые теги.'],
      [2, 'disputed', 'Удалённый тег остаётся в кэше до следующей синхронизации — часами.']
    ], 'При удалении тега записи остаются в кэше до следующего sync_tags.')
  ];

  function ledgerB() {
    var l = JSON.parse(JSON.stringify(LEDGER_A));
    l[0].history.push([2, 'confirmed', 'JOIN на месте, запрос один.']);
    l[1].history.push([2, 'confirmed', 'Тест добавлен.']);
    l[2].history.push(
      [3, 'declined', 'Читатели ходят через кэш тегов. Смесь видна только воркеру.'],
      [3, 'escalated', 'Спор второй раз — замечание вышло из цикла.']
    );
    l[3].history.push([3, 'open', 'снова открыто']);
    l[4].history.push([3, 'declined', 'Остаюсь при своём: sync_tags перезаписывает кэш целиком.'], [3, 'disputed', 'Часы устаревших тегов в кэше — считаю багом.'], [3, 'accepted', 'Спор по major закрыт объяснением writer: reviewer не согласился дважды.']);
    l.splice(2, 0, issue('review.codex-r2-1', 'review.codex', 'convention', 'minor', 'tests/test_tickets.py', null, 'Нет теста на несколько тегов', [
      [2, 'open', 'поднято'], [3, 'fixed', 'параметризованный тест'], [3, 'confirmed', 'Тест добавлен.']
    ], 'JOIN с in_() стоит проверить на списке из нескольких тегов.'));
    return l;
  }

  function ledgerC() {
    var l = ledgerB();
    var it = l.filter(function (x) { return x.id === 'review.opencode-r1-1'; })[0];
    it.history[it.history.length - 1] = [3, 'accepted', 'Понял: очередь перезапускает задачу целиком, читатели идут через кэш.'];
    return l;
  }

  // ===== этапы цикла: порядок и подписи для полосы на странице задачи =====
  var STEPS = [
    { id: 'writer', label: 'writer' },
    { id: 'gate', label: 'гейт' },
    { id: 'review.codex', label: 'codex' },
    { id: 'review.opencode', label: 'opencode' },
    { id: 'triage', label: 'триаж' },
    { id: 'publish', label: 'публикация' }
  ];

  // ===== очередь вопросов =====
  var ASKS = [
    {
      id: 14, run: RUN_ID, from: 'triage', at: '15:52', state: 'open',
      title: 'Может ли читатель увидеть частично обновлённые теги?',
      source: 'api/sync.py:41', reviewer: 'OpenCode',
      text: 'writer дважды отказался исправить блокер, reviewer дважды с этим не согласился. Кто прав?',
      sides: {
        writer: 'Читатели ходят через кэш тегов, который обновляется после завершения sync_tags. Смесь видна только самому воркеру.',
        reviewer: 'Частичное обновление видно читателям — считаю блокером.'
      },
      options: ['Согласиться с writer', 'Согласиться с reviewer', 'Ещё круг с обоими аргументами', 'Отменить задачу']
    },
    {
      id: 21, run: '20261208-1158-vid-2011', from: 'writer', at: '16:02', state: 'open',
      title: 'Вопрос от writer',
      text: 'Индекс на tags.name уже есть в миграции 0131. Добавлять новый или обойтись?',
      options: ['Добавить новый индекс', 'Обойтись существующим']
    }
  ];

  function askById(id) { return store.asks.filter(function (a) { return a.id === id; })[0]; }
  function openAsks(runId) { return store.asks.filter(function (a) { return a.run === runId && a.state === 'open'; }); }

  // ===== граф: полный и компактный =====
  var FULL = {
    width: 1022, height: 340,
    card: { w: 152, h: 72 },
    nodes: {
      writer: { x: 56, y: 129, caption: 'codex' },
      gate: { x: 240, y: 129, caption: 'команда' },
      'review.codex': { x: 444, y: 31, caption: 'codex' },
      'review.opencode': { x: 444, y: 227, caption: 'opencode' },
      triage: { x: 642, y: 129, caption: 'триаж' },
      publish: { x: 850, y: 129, caption: 'действие' }
    },
    start: { x: 24, y: 165 },
    edges: [
      { key: 'start>writer', from: 'start', to: 'writer', d: 'M34 165 L54 165' },
      { key: 'writer>gate', from: 'writer', to: 'gate', d: 'M208 165 L238 165' },
      { key: 'gate>review.codex:pass', from: 'gate', to: 'review.codex', when: 'pass', d: 'M392 165 L408 165 L408 67 L442 67', label: 'pass', lx: 413, ly: 114, anchor: 'start' },
      { key: 'gate>review.opencode:pass', from: 'gate', to: 'review.opencode', when: 'pass', d: 'M392 165 L408 165 L408 263 L442 263' },
      { key: 'gate>writer:fail', from: 'gate', to: 'writer', when: 'fail', d: 'M316 129 L316 95 L132 95 L132 127', label: 'fail · ≤ 3', lx: 224, ly: 88, back: true },
      { key: 'review.codex>triage', from: 'review.codex', to: 'triage', d: 'M596 67 L620 67 L620 150 L640 150' },
      { key: 'review.opencode>triage', from: 'review.opencode', to: 'triage', d: 'M596 263 L620 263 L620 180 L640 180' },
      { key: 'triage>writer:continue', from: 'triage', to: 'writer', when: 'continue', d: 'M718 201 L718 318 L132 318 L132 203', label: 'continue', lx: 425, ly: 311, back: true },
      { key: 'triage>publish:done', from: 'triage', to: 'publish', when: 'done', d: 'M794 165 L848 165', label: 'done', lx: 821, ly: 155 }
    ]
  };

  var COMPACT = {
    width: 680, height: 170,
    card: { w: 116, h: 48 },
    nodes: {
      writer: { x: 16, y: 51, label: 'writer' },
      gate: { x: 152, y: 51, label: 'gate' },
      'review.codex': { x: 288, y: 4, label: 'codex' },
      'review.opencode': { x: 288, y: 98, label: 'opencode' },
      triage: { x: 424, y: 51, label: 'triage' },
      publish: { x: 560, y: 51, label: 'publish' }
    },
    start: { x: 6, y: 75 },
    startR: 3,
    edges: [
      { key: 'start>writer', from: 'start', to: 'writer', d: 'M10 75 L14 75' },
      { key: 'writer>gate', from: 'writer', to: 'gate', d: 'M132 75 L150 75' },
      { key: 'gate>review.codex:pass', from: 'gate', to: 'review.codex', when: 'pass', d: 'M268 75 L278 75 L278 28 L286 28' },
      { key: 'gate>review.opencode:pass', from: 'gate', to: 'review.opencode', when: 'pass', d: 'M268 75 L278 75 L278 122 L286 122' },
      { key: 'gate>writer:fail', from: 'gate', to: 'writer', when: 'fail', d: 'M210 51 L210 30 L74 30 L74 49', back: true },
      { key: 'review.codex>triage', from: 'review.codex', to: 'triage', d: 'M404 28 L414 28 L414 66 L422 66' },
      { key: 'review.opencode>triage', from: 'review.opencode', to: 'triage', d: 'M404 122 L414 122 L414 84 L422 84' },
      { key: 'triage>writer:continue', from: 'triage', to: 'writer', when: 'continue', d: 'M482 99 L482 158 L74 158 L74 101', back: true },
      { key: 'triage>publish:done', from: 'triage', to: 'publish', when: 'done', d: 'M540 75 L558 75' }
    ]
  };
  var COUNT = {
    full: {
      'writer>gate': [223, 146], 'gate>review.opencode:pass': [408, 192],
      'triage>writer:continue': [718, 250], 'review.codex>triage': [620, 108], 'review.opencode>triage': [620, 222], 'gate>writer:fail': [316, 112]
    },
    compact: {
      'writer>gate': [141, 64], 'gate>review.opencode:pass': [278, 98],
      'triage>writer:continue': [482, 128], 'review.codex>triage': [414, 47], 'review.opencode>triage': [414, 103], 'gate>writer:fail': [210, 40]
    }
  };

  // ===== задача SUP-123: три состояния для показа =====
  function nodeKinds() {
    return {
      writer: { kind: 'harness', harness: 'codex', execs: [] },
      gate: { kind: 'command', execs: [] },
      'review.codex': { kind: 'harness', harness: 'codex', execs: [] },
      'review.opencode': { kind: 'harness', harness: 'opencode', execs: [] },
      triage: { kind: 'triage', execs: [] },
      publish: { kind: 'action', execs: [] }
    };
  }

  var ALL_PENDING = { writer: 'pending', gate: 'pending', 'review.codex': 'pending', 'review.opencode': 'pending', triage: 'pending', publish: 'pending' };
  var NO_TAKEN = { 'start>writer': 0, 'writer>gate': 0, 'gate>review.codex:pass': 0, 'gate>review.opencode:pass': 0, 'gate>writer:fail': 0, 'review.codex>triage': 0, 'review.opencode>triage': 0, 'triage>writer:continue': 0, 'triage>publish:done': 0 };

  function buildMain(state) {
    var r = {
      id: RUN_ID, slug: 'SUP-123', stub: false, state: state, task: TASK, description: TICKET_DESCRIPTION, fullTask: FULL_TASK,
      repo: 'supporter-api', base: 'main', branch: 'hz/' + RUN_ID,
      worktree: '~/.local/state/hz/worktrees/' + RUN_ID,
      graph: 'fix-and-review', maxRounds: 6, tokens: { input: 0, output: 0 }, mr: null, criteria: CRITERIA,
      nodes: nodeKinds(), ledger: [], askIds: [14]
    };
    if (state === 'A') {
      r.status = 'review'; r.reason = null; r.round = 2;
      r.elapsedSec = 1210; r.timer = true; r.tokens = { input: 1012000, output: 74000 };
      r.nodes.writer.execs = [W12, W2];
      r.nodes.gate.execs = [G11, G12, G2];
      r.nodes['review.codex'].execs = [RC1, RC2_RUN];
      r.nodes['review.opencode'].execs = [RO1, RO2];
      r.nodes.triage.execs = [T1];
      r.nodeStatus = { writer: 'ok', gate: 'ok', 'review.codex': 'running', 'review.opencode': 'ok', triage: 'pending', publish: 'pending' };
      r.nodeSub = {
        writer: 'готов', gate: 'pass', 'review.codex': 'работает 2:45',
        'review.opencode': 'спор', triage: 'ждёт', publish: 'ждёт'
      };
      r.taken = { 'start>writer': 1, 'writer>gate': 2, 'gate>review.codex:pass': 2, 'gate>review.opencode:pass': 2, 'gate>writer:fail': 1, 'review.codex>triage': 1, 'review.opencode>triage': 1, 'triage>writer:continue': 1, 'triage>publish:done': 0 };
      r.ledger = JSON.parse(JSON.stringify(LEDGER_A));
      r.outcome = outcome(r);
      r.askIds = [];
      r.defaultNode = 'review.codex';
    } else {
      var done = state === 'C';
      r.round = 3; r.timer = false; r.tokens = { input: 1284000, output: 96000 };
      r.nodes.writer.execs = [W12, W2, W3];
      r.nodes.gate.execs = [G11, G12, G2, G3];
      r.nodes['review.codex'].execs = [RC1, RC2, RC3];
      r.nodes['review.opencode'].execs = [RO1, RO2, done ? RO3_C : RO3_B];
      r.nodes.triage.execs = [T1, T2, done ? T3_C : T3_B];
      r.nodeStatus = { writer: 'ok', gate: 'ok', 'review.codex': 'ok', 'review.opencode': 'ok', triage: 'ok', publish: done ? 'ok' : 'pending' };
      r.nodeSub = {
        writer: 'готов', gate: 'pass', 'review.codex': 'approve',
        'review.opencode': done ? 'approve' : 'спор', triage: done ? 'сошлось' : 'нужен ты', publish: done ? 'MR !412' : 'ждёт'
      };
      r.taken = { 'start>writer': 1, 'writer>gate': 3, 'gate>review.codex:pass': 3, 'gate>review.opencode:pass': 3, 'gate>writer:fail': 1, 'review.codex>triage': 3, 'review.opencode>triage': 3, 'triage>writer:continue': 2, 'triage>publish:done': done ? 1 : 0 };
      if (done) {
        r.status = 'done'; r.reason = null; r.elapsedSec = 1700; r.mr = MR;
        r.nodes.publish.execs = [PUBLISH];
        r.ledger = ledgerC();
        r.outcome = outcome(r);
        r.askIds = [];
        r.defaultNode = 'publish';
      } else {
        r.status = 'waiting'; r.reason = 'decision'; r.elapsedSec = 1665;
        r.ledger = ledgerB();
        r.outcome = outcome(r);
        r.defaultNode = 'review.opencode';
      }
    }
    return r;
  }

  // ===== остальные задачи =====
  var OTHER = [
    {
      id: '20261208-1158-vid-2011', slug: 'VID-2011', stub: true, state: null,
      task: 'Видео: превью не обновляется после перекодирования. VID-2011',
      description: 'После перекодирования у видео остаётся прежнее изображение предпросмотра.',
      repo: 'video-api', status: 'waiting', reason: 'question', round: 1, elapsedSec: 1560, mr: null,
      nodeStatus: { writer: 'running', gate: 'pending', 'review.codex': 'pending', 'review.opencode': 'pending', triage: 'pending', publish: 'pending' },
      nodeSub: { writer: 'ждёт ответа' },
      taken: { 'start>writer': 1, 'writer>gate': 0, 'gate>review.codex:pass': 0, 'gate>review.opencode:pass': 0, 'gate>writer:fail': 0, 'review.codex>triage': 0, 'review.opencode>triage': 0, 'triage>writer:continue': 0, 'triage>publish:done': 0 },
      askIds: [21], ledger: [], maxRounds: 6, tokens: { input: 0, output: 0 }, live: false, branch: 'hz/20261208-1158-vid-2011', base: 'main',
      worktree: '~/.local/state/hz/worktrees/20261208-1158-vid-2011', graph: 'fix-and-review'
    },
    {
      id: '20261208-1012-auth-440', slug: 'AUTH-440', stub: true, state: null,
      task: 'Auth: пустой redirect_uri проходит валидацию. AUTH-440',
      description: 'Запрос авторизации с пустым адресом возврата должен завершаться ошибкой валидации.',
      repo: 'auth-service', status: 'review', reason: null, round: 2, elapsedSec: 1310, mr: null,
      nodeStatus: { writer: 'ok', gate: 'ok', 'review.codex': 'running', 'review.opencode': 'pending', triage: 'pending', publish: 'pending' },
      nodeSub: { writer: 'автономный ход', gate: 'pass', 'review.codex': 'работает 2:10', review: '' },
      taken: { 'start>writer': 1, 'writer>gate': 2, 'gate>review.codex:pass': 2, 'gate>review.opencode:pass': 2, 'gate>writer:fail': 0, 'review.codex>triage': 1, 'review.opencode>triage': 1, 'triage>writer:continue': 1, 'triage>publish:done': 0 },
      askIds: [], ledger: [], maxRounds: 6, tokens: { input: 0, output: 0 }, live: true, branch: 'hz/20261208-1012-auth-440', base: 'main',
      worktree: '~/.local/state/hz/worktrees/20261208-1012-auth-440', graph: 'fix-and-review'
    },
    {
      id: '20261208-1140-pay-88', slug: 'PAY-88', stub: true, state: null,
      task: 'Оплата: дубль списания при ретрае webhook. PAY-88',
      description: 'Повторная доставка одного платёжного события должна приводить только к одному списанию.',
      repo: 'billing-worker', status: 'writing', reason: null, round: 0, elapsedSec: 760, mr: null,
      nodeStatus: { writer: 'running', gate: 'pending', 'review.codex': 'pending', 'review.opencode': 'pending', triage: 'pending', publish: 'pending' },
      nodeSub: { writer: 'сессия открыта в терминале' },
      taken: NO_TAKEN, askIds: [], ledger: [], maxRounds: 6, tokens: { input: 0, output: 0 }, live: true, branch: 'hz/20261208-1140-pay-88', base: 'main',
      worktree: '~/.local/state/hz/worktrees/20261208-1140-pay-88', graph: 'fix-and-review'
    },
    {
      id: '20261206-1102-sup-98', slug: 'SUP-98', stub: true, state: null,
      task: 'Тикеты: вложения не удаляются при закрытии тикета. SUP-98',
      description: 'При закрытии обращения нужно удалить связанные с ним вложения.',
      repo: 'supporter-api', status: 'done', reason: null, round: 3, elapsedSec: 1588, mr: { iid: 398, url: 'https://gitlab.example.ru/support/supporter-api/-/merge_requests/398' },
      nodeStatus: { writer: 'ok', gate: 'ok', 'review.codex': 'ok', 'review.opencode': 'ok', triage: 'ok', publish: 'ok' },
      nodeSub: { publish: 'MR !398' },
      taken: { 'start>writer': 1, 'writer>gate': 3, 'gate>review.codex:pass': 3, 'gate>review.opencode:pass': 3, 'gate>writer:fail': 1, 'review.codex>triage': 3, 'review.opencode>triage': 3, 'triage>writer:continue': 2, 'triage>publish:done': 1 },
      askIds: [], ledger: [], maxRounds: 6, tokens: { input: 0, output: 0 }, live: false, branch: 'hz/20261206-1102-sup-98', base: 'main',
      worktree: '~/.local/state/hz/worktrees/20261206-1102-sup-98', graph: 'fix-and-review'
    },
    {
      id: '20261205-0930-sup-71', slug: 'SUP-71', stub: true, state: null,
      task: 'Тикеты: сортировка по тегу игнорирует регистр. SUP-71',
      description: 'При сортировке тикетов нужно учитывать регистр символов в названиях тегов.',
      repo: 'supporter-api', status: 'cancelled', reason: null, round: 2, elapsedSec: 905, mr: null,
      nodeStatus: { writer: 'ok', gate: 'ok', 'review.codex': 'ok', 'review.opencode': 'pending', triage: 'pending', publish: 'pending' },
      nodeSub: {},
      taken: { 'start>writer': 1, 'writer>gate': 2, 'gate>review.codex:pass': 2, 'gate>review.opencode:pass': 2, 'gate>writer:fail': 0, 'review.codex>triage': 1, 'review.opencode>triage': 1, 'triage>writer:continue': 1, 'triage>publish:done': 0 },
      askIds: [], ledger: [], maxRounds: 6, tokens: { input: 0, output: 0 }, live: false, branch: 'hz/20261205-0930-sup-71', base: 'main',
      worktree: '~/.local/state/hz/worktrees/20261205-0930-sup-71', graph: 'fix-and-review'
    }
  ];

  // ===== очередь и счётчики (общие для главной и страницы задачи) =====
  var store = { asks: JSON.parse(JSON.stringify(ASKS)) };
  function answerKey(a) { return 'hz.mockup.answer.' + a.run + '.' + a.id; }
  function restoreAnswers() {
    store.asks.forEach(function (a) {
      try {
        var saved = JSON.parse(sessionStorage.getItem(answerKey(a)));
        if (saved && typeof saved.text === 'string') {
          a.answer = saved;
          a.state = 'answered';
        }
      } catch (e) { /* Браузер может запретить хранилище для file://. */ }
    });
  }
  restoreAnswers();

  function outcome(run) {
    var o = { remarks: run.ledger.length, fixed: 0, accepted: 0, escalated: 0, open: 0, assumptions: [], unasked: [], openBlocking: [], disputedClosed: [] };
    run.ledger.forEach(function (i) {
      var h = i.history, last = h[h.length - 1][1];
      if (last === 'confirmed') o.fixed++;
      else if (last === 'accepted') { if (h.some(function (x) { return x[1] === 'disputed'; })) o.disputedClosed.push(i); else o.accepted++; }
      else if (last === 'escalated') { o.escalated++; o.openBlocking.push(i); }
      else if (last === 'disputed') o.openBlocking.push(i);
      else o.open++;
    });
    Object.keys(run.nodes).forEach(function (k) {
      (run.nodes[k].execs || []).forEach(function (e) {
        if (e.result && e.result.assumptions) e.result.assumptions.forEach(function (a) { if (o.assumptions.indexOf(a) < 0) o.assumptions.push(a); });
        if (e.result && e.result.changes) e.result.changes.forEach(function (c) { if (c.basis === 'none' && c.risk === 'safe' && !o.unasked.some(function (u) { return u.what === c.what; })) o.unasked.push(c); });
      });
    });
    return o;
  }

  function counts(ledger) {
    var c = { fixed: 0, declined: 0, escalated: 0, open: 0 };
    ledger.forEach(function (i) {
      var s = i.history[i.history.length - 1][1];
      if (s === 'confirmed' || s === 'fixed' || s === 'accepted') c.fixed++;
      else if (s === 'declined') c.declined++;
      else if (s === 'escalated' || s === 'disputed') c.escalated++;
      else c.open++;
    });
    return c;
  }

  function getRun(id, state) {
    if (!id || id === RUN_ID || id === 'sup-123') {
      var s = (state || 'B').toUpperCase();
      var r = buildMain(s === 'A' ? 'A' : s === 'C' ? 'C' : 'B');
      r.counts = counts(r.ledger);
      return r;
    }
    var st = OTHER.filter(function (x) { return x.id === id || x.slug.toLowerCase() === id.toLowerCase(); })[0] || OTHER[0];
    return JSON.parse(JSON.stringify(st));
  }

  function listRuns() {
    var main = buildMain('B');
    main.counts = counts(main.ledger);
    var list = [
      { id: RUN_ID, slug: 'SUP-123', task: TASK, description: main.description, repo: main.repo, status: main.status, reason: main.reason, round: main.round, maxRounds: 6, elapsedSec: main.elapsedSec, live: false, mr: null, askIds: main.askIds, href: 'run.html', counts: main.counts }
    ].concat(OTHER.map(function (o) {
      return {
        id: o.id, slug: o.slug, task: o.task, description: o.description, repo: o.repo, status: o.status, reason: o.reason, round: o.round, maxRounds: o.maxRounds,
        elapsedSec: o.elapsedSec, live: o.live, mr: o.mr, askIds: o.askIds, href: 'run.html?run=' + o.id, counts: null
      };
    }));
    return list;
  }

  // ===== записи терминала =====
  var TERMINAL = [
    {
      title: 'Выбрать или завести задачу',
      note: '`hz` показывает задачи и что в каждой ждёт тебя. Веб открывается кнопкой в навигации, терминал остаётся местом команд.',
      prompt: 'hz',
      lines: [
        ['out', '  ЗАДАЧИ'],
        ['out', '  ЧТО ЖДЁТ ТЕБЯ'],
        ['warn', '  ⏸ SUP-123    ждёт решения   спор по sync_tags      hz ask show 14'],
        ['warn', '  ✎ VID-2011   ждёт ответа    вопрос от writer       hz ask show 21'],
        ['out', '  ИДЁТ'],
        ['run', '  ● AUTH-440   на ревью       круг 2                  hz attach 20261208-1012-auth-440'],
        ['run', '  ● PAY-88     пишет          сессия открыта в терминале'],
        ['out', '  СДЕЛАНО'],
        ['ok', '  ✓ SUP-98     готово         MR !398'],
        ['out', '  новая задача: hz new <ключ или текст>']
      ]
    },
    {
      title: 'Решения на входе, затем writer открывается в Codex',
      note: 'Фабрика создаёт ветку и worktree и спрашивает три необязательных вещи. Что запишешь здесь, потом охраняется кодом. Пустая строка — пропустить.',
      prompt: 'hz new SUP-123',
      lines: [
        ['ok', '▲ supporter-api · ветка hz/20261208-1215-sup-123'],
        ['out', '  Что считать готовым? (пустая строка — конец)'],
        ['in', '  > Ручка отвечает быстрее 500 мс на проекте с 2 000 тегов'],
        ['in', '  > Пустой тег возвращает пустой список'],
        ['in', '  >'],
        ['out', '  Чем доказать? Для каждого критерия: cmd: или test:'],
        ['in', '  > cmd: python repro_sup123.py --p95 500'],
        ['in', '  > test: tests/test_tickets.py::test_empty_tag'],
        ['out', '  Какие файлы менять? (через запятую, пусто — любые)'],
        ['in', '  > api/tickets/**, api/tags_service.py, tests/test_tickets.py, migrations/'],
        ['ok', '▲ пакет задачи собран, writer открывается в Codex']
      ]
    },
    {
      title: 'Сдать на ревью: сначала гейт',
      note: 'Выходишь из Codex — фабрика сначала запускает гейт. Зелёный: спрашивает, что дальше. Красный: предлагает вернуть writer с логом.',
      prompt: '(выход из Codex)',
      lines: [
        ['out', '● гейт            make check · зелёный, 41 с'],
        ['ok', '▲ Сессия writer завершена: 3 файла, +58 −13'],
        ['out', '  Что дальше?'],
        ['out', '    1  На ревью'],
        ['out', '    2  Вернуться к writer'],
        ['out', '    3  Отложить'],
        ['in', '  > 1'],
        ['ok', '▲ коммит a1b2c3, цикл ревью запущен: до 6 кругов без тебя. Терминал можно закрыть.'],
        ['out', ''],
        ['out', '  Если гейт красный:'],
        ['warn', '⚠ гейт не прошёл: линтер, 1 ошибка'],
        ['out', '    1  Вернуть writer с логом'],
        ['out', '    2  Всё равно на ревью'],
      ]
    },
    {
      title: 'Цикл крутится сам',
      note: 'Гейт, оба reviewer, возврат writer — без тебя. В терминале одна строка на шаг и сводка на круг.',
      prompt: '(терминал, где открыта задача)',
      lines: [
        ['out', '● gate            pass 41 с'],
        ['run', '● review.codex    работает 2:10    ● review.opencode    работает 1:48'],
        ['out', '  круг 1 · codex: 1 blocker, 1 minor · opencode: 2 major, 1 nit'],
        ['out', '  ▸ writer исправляет, блокирующих: 3'],
        ['out', '● writer          работал 3:58'],
        ['out', '● gate            pass 44 с'],
        ['out', '  круг 2 · codex: 1 minor · opencode: спор по review.opencode-r1-1']
      ]
    },
    {
      title: 'Тебя зовут, только когда без тебя нельзя',
      note: 'Спор превращается в вопрос с вариантами. Вопрос появляется в терминале, в общей очереди и в уведомлении macOS.',
      prompt: '(терминал, где открыта задача)',
      lines: [
        ['warn', '⚠ нужно решение · вопрос 14 · спор по блокеру review.opencode-r1-1'],
        ['out', '  sync_tags обновляет теги без транзакции'],
        ['out', '    writer:   читатели ходят через кэш, смесь видна только воркеру'],
        ['out', '    reviewer:  частичное обновление видно читателям'],
        ['out', '    1  Согласиться с writer'],
        ['out', '    2  Согласиться с reviewer'],
        ['out', '    3  Вернуться к writer и обсудить'],
        ['out', '    4  Открыть worktree'],
        ['out', '    5  Отменить задачу'],
        ['in', '  > 1'],
        ['ok', '  ✓ записано: принять позицию writer. замечание закрыто, цикл продолжается']
      ]
    },
    {
      title: 'Забрать результат',
      note: 'Дальше всё как сейчас: бот в CI и человек смотрят MR.',
      prompt: '(терминал, где открыта задача)',
      lines: [
        ['ok', '▲ готово · 3 круга · 27 мин'],
        ['out', '  Draft MR !412   https://gitlab…/merge_requests/412'],
        ['out', '  отчёт           http://127.0.0.1:7331/runs/20261208-1215-sup-123']
      ]
    }
  ];

  // ===== страница графа =====
  var settings = {
    writer: { harness: 'codex', interactive: 'true', permissions: 'workspace-write', session: 'persistent', skill: 'skills/hz-writer/SKILL.md', prompt: 'prompts/writer-fix.md', output: 'schemas/round.json', model: '— (модель Codex по умолчанию)', mcp: 'default', timeout: '30m' },
    gate: { run: 'make check', timeout: '10m' },
    'review.codex': { preset: 'review', harness: 'codex', prompt: 'prompts/review-codex.md', skill: 'skills/hz-reviewer/SKILL.md', permissions: 'read-only', session: 'fresh', output: 'schemas/verdict.json', model: '— (модель Codex по умолчанию)', mcp: 'none', timeout: '20m' },
    'review.opencode': { preset: 'review', harness: 'opencode', prompt: 'prompts/review-opencode.md', skill: 'skills/hz-reviewer/SKILL.md', permissions: 'read-only', session: 'fresh', output: 'schemas/verdict.json', model: '— (модель OpenCode по умолчанию)', mcp: 'none', timeout: '20m' },
    triage: { blocking: '[blocker, major]', max_rounds: 4 },
    publish: { uses: 'gitlab.push_and_open_mr', draft: true }
  };
  var presets = { review: { kind: 'harness', permissions: 'read-only', session: 'fresh', output: 'schemas/verdict.json' } };
  var inputs = [
    { name: 'task', type: 'string', required: 'да', description: 'Jira-ключ, текст или путь к файлу' },
    { name: 'repo', type: 'string', required: 'да', description: '' },
    { name: 'base', type: 'string', required: 'нет', description: 'по умолчанию main' }
  ];
  var entries = [['write', 'writer', 'hz new: writer открывается в терминале'], ['review', 'gate', 'hz review: цикл ревью']];

  return {
    runId: RUN_ID, steps: STEPS, asks: store.asks, graph: { full: FULL, compact: COMPACT, name: 'fix-and-review', title: 'writer и два reviewer', count: COUNT },
    settings: settings, presets: presets, inputs: inputs, entries: entries, terminal: TERMINAL,
    getRun: getRun, listRuns: listRuns, clock: function (sec) { return clock(sec); },
    askById: askById, openAsks: openAsks, restoreAnswers: restoreAnswers,
    answer: function (id, n, text) {
      var a = store.asks.filter(function (x) { return x.id === id; })[0];
      if (!a || a.state !== 'open') return null;
      a.state = 'answered';
      a.answer = { n: n || null, text: text || a.options[n - 1] || '' };
      try { sessionStorage.setItem(answerKey(a), JSON.stringify(a.answer)); }
      catch (e) { /* Ответ останется на текущей странице. */ }
      return a;
    }
  };
})();
