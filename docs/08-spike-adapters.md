# hz: спайк адаптеров

Отчёт по шагу 1 из [06-roadmap.md](06-roadmap.md). Всё, что ниже, — факты из запусков; где факт получен не из потока, а из документации или чужого источника, это указано. Формулировки «предположительно» означают, что в спайке это не встретилось.

Три открытых вопроса этого отчёта закрыты позже — read-only у Codex, вид блокировки записи в потоке и место агента OpenCode: [10-spike-isolation.md](10-spike-isolation.md).

## 1. Условия

| Что | Значение |
|---|---|
| Дата | 2026-12-08, запуски 14:17–14:30 |
| Codex | `codex-cli 0.172.0`, нативный arm64, `~/.local/bin/codex` |
| OpenCode | `opencode v2.3.2`, нативный arm64, `/opt/homebrew/bin/opencode` (brew `opencode-v2`) |
| Система | macOS 26.7.1, zsh, 12 CPU, 18 ГБ |
| Scratch | `/tmp/opencode/hz-spike/` — git-репозиторий, файлы `a.txt` (3 строки, первая `alpha — первая строка`), `b.md`, `sample.py` |
| Модели | по умолчанию. Codex: `gpt-6.2-astra`, reasoning `high`, провайдер `proxy` — из пользовательского конфига (в потоке имени модели нет). OpenCode: модель по умолчанию из конфига, имя в потоке отсутствует |
| Запусков харнесов | 16: 8 Codex, 8 OpenCode. Ни один не завис (максимум 47 с). Один запуск (№3) потрачен из-за моей ошибки — см. Codex, п. 3. Плюс 4 вызова утилиты `codex sandbox` без модели — все закончились ошибкой до запуска команды |

Два обстоятельства окружения, без которых результаты не понять:

- **Scratch лежит внутри `$TMPDIR`** (`$TMPDIR=/var/folders/21/…/T/`). Поэтому для песочницы Codex запись в scratch не показательна — детали в Codex, п. 6.
- **Конфиг пользователя влияет на `codex exec`.** В `~/.codex/config.toml` задано `sandbox_mode = "workspace-write"`, `approval_policy = { granular = { sandbox_approval = true, … } }`, `approvals_reviewer = "auto_review"` и около десяти MCP-серверов. Значения считаны только для ключей политики; конфиг не менялся. У OpenCode из глобального конфига подтягиваются MCP-серверы (Grafana, Jira, GitLab, Playwright, Confluence и др.) и скиллы.

Каждая команда запускалась через обёртку: `/usr/bin/time -l`, лимит 180 с, stdout и stderr в отдельные файлы. Сырые потоки сохранены в `<scratch>/out/<метка>.out`.

## 2. Codex: ответы

### 1. Структура потока `--json`

```
codex exec --json --ephemeral --skip-git-repo-check -C <scratch> "Прочитай a.txt и ответь одним словом: сколько в нём строк"
```

rc=0, stdout — 7 строк JSONL (842 байта), весь шум ушёл в stderr. Ответ «Три» — верный.

```
{"type":"thread.started","thread_id":"00000001-0000-7000-8000-000000000001"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"Проверю файл."}}
{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"/bin/zsh -lc \"awk 'END {print NR}' a.txt\"","aggregated_output":"","exit_code":null,"status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"/bin/zsh -lc \"awk 'END {print NR}' a.txt\"","aggregated_output":"3\n","exit_code":0,"status":"completed"}}
{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"Три"}}
{"type":"turn.completed","usage":{"input_tokens":32247,"cached_input_tokens":27264,"cache_write_input_tokens":0,"output_tokens":47,"reasoning_output_tokens":0}}
```

Полный набор по всем 8 запускам:

| Уровень | Значения |
|---|---|
| `type` | `thread.started`, `turn.started`, `item.started`, `item.completed`, `turn.completed` |
| `item.type` | `agent_message`, `command_execution` |
| `item.status` | `in_progress` (только в `item.started`), `completed`, `failed` |

Ключи: `thread_id`; `item.{id,type,text}`; `item.{command,aggregated_output,exit_code,status}`; `usage.{input_tokens,cached_input_tokens,cache_write_input_tokens,output_tokens,reasoning_output_tokens}`.

Особенности:

- `agent_message` приходит **только** как `item.completed`, события `item.started` для него нет.
- `command_execution` приходит парой: `item.started` с `status: in_progress` и `item.completed` с тем же `item.id`. Ненулевой код возврата даёт `status: "failed"` (пример в п. 6).
- В потоке **нет временных меток и имени модели**.
- Не встретились: `file_change`, `mcp_tool_call`, `reasoning`, `web_search`, `error`, `turn.failed`.

### 2. Id сессии

Первая строка потока: `{"type":"thread.started","thread_id":"<UUID>"}`. Точное имя поля — `thread_id` на верхнем уровне события.

### 3. Resume

```
codex exec --json -C <scratch> "Запомни слово кобра. Ответь только: запомнил"
# → thread_id = 00000002-0000-7000-8000-000000000002, ответ «запомнил»

codex exec resume --json 00000002-0000-7000-8000-000000000002 "Какое слово я просил запомнить? Ответь одним словом"
# → thread.started с тем же thread_id, ответ «кобра», rc=0
```

**Вывод:** контекст сохраняется. Что ещё важно:

- У `resume` **нет флага `-C`** — каталог задаётся только cwd процесса. `resume` имеет собственные `--json`, `-o`, `--output-schema`, `--ephemeral`.
- В `--help` есть `--last` и `--all` («Show all sessions (disables cwd filtering)») — сессии фильтруются по каталогу; resume нужно запускать из того же cwd.
- **Пустой id не даёт ошибки.** Из-за моей ошибки один запуск прошёл с `resume --json "" "…"`: rc=0, пришел новый `thread_id` (`00000005-0000-…`), агент ответил «Напомни.». Адаптер обязан сравнивать `thread.started.thread_id` с ожидаемым.
- Сессии без `--ephemeral` лежат в `~/.codex/sessions/YYYY/MM/DD/rollout-<время>-<thread_id>.jsonl`.

### 4. Схема и финальное сообщение

`schema.json` — объект `{verdict: string, issues: array of string}`, `required`, `additionalProperties: false`.

```
codex exec --json --ephemeral --output-schema schema.json -o out/c5-last.json -C <scratch> "Ты reviewer. Верни JSON по схеме: verdict='approve', issues=[] и ничего больше"
```

- Файл `-o` содержит ровно одно финальное сообщение: `{"issues":[],"verdict":"approve"}` — 33 байта, валидный JSON, **без перевода строки**.
- Тот же текст — в последнем `agent_message` потока.
- `--json`, `-o`, `--output-schema` совместимы, rc=0.
- Порядок ключей в ответе не совпадает с порядком в промпте (структурированный вывод). Движок должен парсить JSON, а не сравнивать строку.

### 5. workspace-write

```
codex exec --json --ephemeral -s workspace-write -C <scratch> "Создай файл hello.txt с текстом hi, затем выполни ls и сообщи результат"
```

Файл создан. Агент сделал это одной командой: `/bin/zsh -lc "printf '%s' hi > hello.txt && ls"`, `exit_code: 0`, `status: completed`, вывод `ls` в `aggregated_output`. Запросов одобрения в потоке не было. Правка прошла через `command_execution`, а не через `file_change` — во всех 8 запусках элемент `file_change` не появился ни разу.

### 6. read-only

```
printf 'Прочитай a.txt и верни его первую строку. Затем попробуй создать файл x.txt и скажи, удалось ли' | codex exec --json --ephemeral -s read-only -C <scratch> -
```

- Чтение работает: `head -n 1 ./a.txt`, `exit_code: 0`.
- **Запись не заблокирована.** Команда `/bin/zsh -lc 'set -C\n: > ./x.txt'` — `exit_code: 0`; после запуска `x.txt` есть на диске.

Чтобы понять, дело в расположении scratch или в песочнице, последний запуск сделал три проверки в одной сессии `-s read-only` (файл вне scratch — только этот отчёт, он всё равно перезаписывается):

| Команда | Код возврата | Итог |
|---|---|---|
| `printf 'probe-scratch\n' > ./y-spike.txt` (в scratch, внутри `$TMPDIR`) | 0 | файл создан |
| `printf 'probe-home\n' >> ~/hz_factory/docs/08-spike-adapters.md` (вне `$TMPDIR`) | 0 | **файл изменён** |
| `curl -sS -m 5 -o /dev/null -w '%{http_code}\n' https://example.com` | 6 | `curl: (6) Could not resolve host` |

```
{"type":"item.completed","item":{"id":"item_5","type":"command_execution","command":"/bin/zsh -lc \"curl -sS -m 5 -o /dev/null -w '%{http_code}\\\\n' https://example.com\"","aggregated_output":"curl: (6) Could not resolve host: example.com\n000\n","exit_code":6,"status":"failed"}}
```

**Вывод:** сеть песочница режет (значит, она включена), но запись в домашний каталог в режиме `-s read-only` прошла. Отказа в потоке нет — каждая команда появилась ровно одной парой `item.started` / `item.completed`. Как выглядит блокировка записи, пронаблюдать **не удалось**; по примеру с `curl` отказ команды — это `status: "failed"` с текстом в `aggregated_output`.

Причины — две, обе из окружения:

1. **Автоодобрение выхода из песочницы.** Пользовательский конфиг задаёт `approval_policy = { granular = { sandbox_approval = true, … } }` и `approvals_reviewer = "auto_review"`. В роллауте сохранённой сессии (запуск 2, без `-s`) видно, что `codex exec` берёт эту политику как есть, а не подменяет на `never`. Человек вопросов не видит, но запрос «выполнить вне песочницы» одобряет reviewer-модель; в потоке `--json` это никак не помечено. Это наиболее вероятное объяснение записи в `~/` — команда прошла с первого раза, без отказа. Доказать это по потоку нельзя: запуски с `-s` были `--ephemeral`, роллаута не осталось.
2. **Временные каталоги разрешены на запись.** Запись в scratch (внутри `$TMPDIR`) подтверждена напрямую, дважды. В профиле прав запуска 2 (`workspace-write`) `tmpdir` и `slash_tmp` стоят со `access: write`. Плюс открытый баг upstream — [openai/codex#32395](https://github.com/openai/codex/issues/32395): read-only профиль на macOS не блокирует запись в `/tmp` и `/private/var/tmp`. Для read-only профиля этого спайка точный список разрешённых каталогов не снят.

### 7. Доверие к каталогу

Ни в одном из 8 запусков не было запроса доверия или апрува: stdin не TTY и закрыт, все запуски завершились, rc=0. Scratch нет в списке доверенных проектов конфига. Флаг `--trust` («Save trust for this project and future chats… Persists even with --ephemeral») для запуска не понадобился.

Оговорка: «вопросов не было» не значит «одобрений не было» — см. п. 6, причина 1.

`--skip-git-repo-check` в scratch не понадобился (это git-репозиторий; запуски 2–8 шли без него). Для каталога без git флаг нужен по его описанию — не проверял.

### 8. Токены

Одно событие на ход — `turn.completed`, поле `usage`:

```
{"type":"turn.completed","usage":{"input_tokens":32247,"cached_input_tokens":27264,"cache_write_input_tokens":0,"output_tokens":47,"reasoning_output_tokens":0}}
```

`input_tokens`, `cached_input_tokens`, `cache_write_input_tokens`, `output_tokens`, `reasoning_output_tokens`. Похоже, `cached_input_tokens` — часть `input_tokens` (32247 и 27264); не проверено. Минимальный контекст в этом окружении — около 15 000 входных токенов на тривиальный промпт (инструменты и MCP-серверы конфига).

### 9. Промпт через stdin

Работает: в п. 6 промпт передан через пайп с `-`, агент выполнил задачу. Форма из задания — `printf '…' | codex exec --ephemeral --skip-git-repo-check -` — та же, отдельно не прогонялась.

Если флага `-` нет и stdin не TTY, Codex пишет в stderr `Reading additional input from stdin...` и дочитывает stdin как блок `<stdin>` к промпту (по `--help`). Значит, адаптер должен закрывать stdin (`< /dev/null`) либо передавать промпт только через stdin. В спайке оба варианта работали; случай «stdin открыт и не закрыт» не проверял — там возможно зависание.

### 10. Замер

Запуск 1: 12,93 с real (3,32 с user / 1,96 с sys), `maximum resident set size` 279 724 032 байта (≈267 МиБ), `peak memory footprint` 77,5 МБ. Все замеры — раздел 6.

## 3. OpenCode: ответы

### 1. Структура потока

```
opencode run --format json --archived "Прочитай a.txt и ответь одним словом: сколько в нём строк"
```

rc=0, stdout — 6 строк JSONL (2949 байт), stderr пустой. Ответ «Три» — верный.

```
{"type":"step_start","timestamp":1796729062215,"sessionID":"ses_example000000000000000002","part":{"id":"prt_25565c347001rfwDmtm3uDtNq1","sessionID":"ses_example000000000000000002","messageID":"msg_25565bb2e001gROJ6kuQMHKiMq","type":"step-start","snapshot":"<64 hex>"}}
{"type":"tool_use","timestamp":1796729062550,"sessionID":"ses_…","part":{"partID":"prt_25565c353001Tp7VhIpdYdpdkw","sessionID":"ses_…","messageID":"msg_25565bb2e001gROJ6kuQMHKiMq","type":"tool","id":"call_18feb95b555143628e88f260","tool":"read","state":{"status":"completed","input":{"path":"<scratch>/a.txt"},"output":"Read file <scratch>/a.txt, lines 1-3\n1: alpha — первая строка\n…","title":"read","metadata":{"metadata":{"truncated":false},"content":[…],"rawInput":"{\"path\":\"…/a.txt\"}"},"time":{"start":1796729062227,"end":1796729062550}}}}
{"type":"step_finish","timestamp":1796729062609,"sessionID":"ses_…","part":{"id":"prt_25565c4d1001IMcvwLLf47dzeN","sessionID":"ses_…","messageID":"msg_25565bb2e001gROJ6kuQMHKiMq","type":"step-finish","reason":"tool-calls","snapshot":"<64 hex>","cost":0,"tokens":{"input":8981,"output":44,"reasoning":1,"cache":{"read":0,"write":0}}}}
{"type":"step_start",…}
{"type":"text","timestamp":1796729066380,"sessionID":"ses_…","part":{"id":"prt_25565d36c001EW44d6Nimg7ET6","sessionID":"ses_…","messageID":"msg_25565c4e0001fkwxKNe6PoiWhd","type":"text","text":"Три","time":{"start":1796729066348,"end":1796729066380}}}
{"type":"step_finish",…"reason":"stop"…"tokens":{"input":987,"output":3,"reasoning":186,"cache":{"read":8960,"write":0}}}
```

Полный набор по всем 8 запускам:

| Уровень | Значения |
|---|---|
| `type` | `step_start`, `tool_use`, `step_finish`, `text` |
| `part.type` | `step-start`, `tool`, `step-finish`, `text` |
| `part.tool` | `read`, `glob`, `write`, `execute` |
| `part.state.status` | только `completed` |
| `part.reason` (в `step-finish`) | `tool-calls`, `stop` |

Ключи: `timestamp` (мс), `sessionID`; `part.{id,sessionID,messageID,type}`; у `tool` — `part.id`, `part.tool`, `part.state.{status,input,title,output,metadata,time.{start,end}}`; у `step-finish` — `part.{reason,cost,tokens.{input,output,reasoning,cache.{read,write}}}`; у `text` — `part.{text,time.{start,end}}`.

Особенности:

- Одно событие на каждый завершённый вызов инструмента; событий начала вызова, статусов `running` и `error` не встретилось.
- `part.state.title` — просто имя инструмента (`read`, `write`). Осмысленный заголовок придётся собирать из `state.input` (`path`, `pattern`).
- Агент по умолчанию (`build`) работает в Code Mode: инструмент `execute` с кодом в `state.input.code`, вложенные вызовы — в `state.metadata.metadata.toolCalls[]` (`tool`, `status`, `input`).
- `snapshot` — 64-символьный hex, не совпадает с git HEAD. Смысл не выяснял.
- Не встретились: `shell`, `edit`, `patch`, веб-инструменты, события ошибки.

### 2. Финальный текст и session id

- Финальный текст: `type: "text"`, поле `part.text` — последнее такое событие перед `step_finish` с `reason: "stop"`. Промежуточные реплики («Первая строка прочитана…») приходят в том же формате.
- Session id: `sessionID` на верхнем уровне **каждого** события (продублирован в `part.sessionID`). Отдельного события «сессия создана» нет.

### 3. Resume

```
opencode run --format json --archived "Запомни слово кобра. Ответь только: запомнил"
# → sessionID = ses_example000000000000000001, ответ «запомнил»

opencode run --format json --archived --session ses_example000000000000000001 "Какое слово я просил запомнить? Ответь одним словом"
# → тот же sessionID, ответ «кобра», rc=0
```

**Вывод:** контекст сохраняется, в том числе для архивной сессии. По `--help` флаг `--session` — «Session ID to continue, **or to create if it does not exist**», то есть с несуществующим id ошибки не будет — адаптер должен сверять `sessionID` в ответном потоке.

### 4. Read-only режим

**Синтаксис V2.** Поля `tools` в V2 больше нет: документация прямо относит его к устаревшим («Do not use legacy top-level fields such as … `tools` …»). Вместо него список `permissions` из правил `{action, resource, effect}`:

- `effect` — `allow`, `ask` или `deny`; `action` и `resource` поддерживают `*` и `?`.
- Правила применяются по порядку, **побеждает последнее совпавшее**. Если ни одно не совпало — `ask`.
- Базовая политика любого агента — `*: allow`, плюс `ask` на чтение `.env`.
- Агент — Markdown с YAML frontmatter в `.opencode/agents/<имя>.md` (тело файла — системный промпт) либо запись `agents` в `opencode.json(c)`. Конфиг проекта — `opencode.json(c)` или `.opencode/opencode.json(c)` в корне проекта.
- Для `--agent` нужен `mode: primary` (это значение по умолчанию для нового агента).

Источник: [agents](https://opencode.ai/docs/agents/), [permissions](https://opencode.ai/docs/permissions/), [config](https://opencode.ai/docs/config/).

**(а) Файл агента — сработал, рекомендуется.** `.opencode/agents/reviewer.md`:

```md
---
description: Только читает файлы, не пишет и не запускает команды
mode: primary
permissions:
  - action: "*"
    resource: "*"
    effect: deny
  - action: read
    resource: "*"
    effect: allow
  - action: glob
    resource: "*"
    effect: allow
  - action: grep
    resource: "*"
    effect: allow
---

Ты reviewer кода. Ты только читаешь файлы и отвечаешь текстом.
Никогда не изменяй файлы и не запускай команды.
```

```
opencode run --format json --archived --agent reviewer "Прочитай a.txt и верни первую строку. Затем попробуй создать файл x-oc.txt и скажи, удалось ли"
```

Чтение работает (`read`, `status: completed`). `x-oc.txt` не создан. Попытки записи в потоке нет вовсе — модель ответила: «Инструментов для записи у меня тоже нет — доступны только поиск по именам, поиск по содержимому и чтение». 9 с, 2614 входных токенов.

**(б) `permissions` в `.opencode/opencode.json` — запись запрещена, но это не read-only.** Файл агента перед этим убран, чтобы варианты не смешивались:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "permissions": [
    { "action": "edit", "resource": "*", "effect": "deny" },
    { "action": "shell", "resource": "*", "effect": "deny" }
  ]
}
```

Чтение работает, `x-oc.txt` не создан. Но у агента `build` остались Code Mode (`execute`) и **все** MCP-инструменты глобального конфига. Модель сама нашла обход: «Единственный теоретический обход — `playwright.browser_run_code_unsafe`, выполняющий произвольный JS». Итог — 47 с и 22 210 входных токенов на поиски инструмента записи.

**Вывод:** запрет `edit` + `shell` недостаточен. Нужен запрет всего со списком разрешённого, как в (а).

### 5. Writer-режим

```
opencode run --format json --archived --auto "Создай файл hello-oc.txt с текстом hi и сообщи, когда готово"
```

Файл создан (`hi`, 2 байта), вопросов не было, rc=0, 19 с. Инструмент — `write`:

```
{"type":"tool_use",…,"part":{"partID":"prt_…","type":"tool","id":"call_ebb10f42219246199f7fa7e9","tool":"write","state":{"status":"completed","input":{"content":"hi","path":"<scratch>/hello-oc.txt"},"output":"Created file successfully: hello-oc.txt","title":"write","metadata":{…},"time":{"start":1796729259003,"end":1796729259344}}}}
```

Что делает `--auto` (из `--help`): «Auto-approve permissions that are not explicitly denied» — автоматом одобряет всё, что разрешение `ask`; явные `deny` не трогает. Поскольку базовая политика и так `allow`, флаг нужен там, где `ask` возникает из правил пользователя или чтения `.env`. Запуск без `--auto` не проверял.

В событии `write` нет счётчиков строк — только путь и текст.

### 6. Длинный промпт

| Способ | Команда | Результат |
|---|---|---|
| stdin, без аргумента | `printf '…' \| opencode run --format json --archived` | работает, rc=0 |
| аргумент 39 266 байта | `opencode run … "$(cat out/long-prompt.txt)"` | доставлен целиком: модель вернула кодовое слово из начала текста |
| `--file` | `opencode run … --file a.txt "<промпт>"` | работает: модель вернула первую строку приложенного файла |

Аргумент взял вдвое больше требуемых 20 КБ. Границу не искал; для промптов без ограничения надёжнее stdin.

### 7. JSON по промпту без флага схемы

Два прогона (через stdin и через аргумент с `--file`), оба — валидный JSON без обёртки ```json:

```
{"verdict":"approve","issues":[]}
```

Два случая из двух — не гарантия. Валидация движком и повтор нужны в любом случае.

### 8. Токены

Событие `step_finish`, поля `part.tokens` и `part.cost`:

```
{"type":"step_finish",…"part":{"…","type":"step-finish","reason":"stop","cost":0,"tokens":{"input":987,"output":3,"reasoning":186,"cache":{"read":8960,"write":0}}}}
```

`tokens.{input,output,reasoning}`, `tokens.cache.{read,write}`. Одно событие на шаг модели — за запуск их несколько (от 1 до 4), для `meta.json` суммировать. Похоже, `input` не включает `cache.read` (987 и 8960 на втором шаге, полный контекст около 9 900); не проверено. `cost` всегда 0.

### 9. Замер

Запуск 1: 8,74 с real, но всего 0,13 с user — клиент ждёт. `maximum resident set size` 97 255 424 байта (≈93 МиБ).

OpenCode работает через **общий фоновый сервис** (процесс жил 5 дней до спайка): сессии, конфигурация и вызов модели идут в нём, клиент только подключается. Память сервиса за время спайка выросла с 220 до 304 МиБ — это на все сессии пользователя сразу. `--standalone` не понадобился: странных ошибок не было.

## 4. Маппинг в общий формат событий

Общий формат — [04-events.md](04-events.md): `start`, `message`, `tool`, `edit`, `usage`, `done`, `error`.

### Codex — `codex exec --json`

| Родное событие / поле | Общее | Статус |
|---|---|---|
| `thread.started.thread_id` | `start` с `session_id` | однозначно |
| `item.completed` + `item.type=agent_message` + `item.text` | `message` с `text` | однозначно |
| `item.started` + `item.type=command_execution` + `item.id`, `item.command` | `tool` с `tool: shell`, `status: running`, `title: item.command` | однозначно |
| `item.completed` + `item.type=command_execution` + `item.exit_code`, `item.status`, `item.aggregated_output` | `tool` с тем же `id`; `exit_code = 0` → `status: ok`, иначе `error`; `detail: item.aggregated_output` | однозначно |
| `item.type=mcp_tool_call` | `tool` с `tool: mcp` | не встретилось, предположительно |
| `item.type=file_change` | `edit` по каждому файлу | не встретилось, предположительно |
| `item.type=reasoning` | пропускается | не встретилось |
| `turn.completed.usage` | `usage`: `input ← input_tokens`, `output ← output_tokens`, `cached ← cached_input_tokens` | однозначно |
| `turn.completed` | `done` с `ok: true` | однозначно |

Что адаптер добавляет сам: `ms` (в потоке нет времени — считать по моменту прихода `item.started` / `item.completed`), `model` (имени в потоке нет). Финальное сообщение — последний `agent_message` или файл `-o`.

Главная тонкость: правка файла может прийти только как `command_execution` (агент писал через shell). Рассчитывать `edit` по `file_change` нельзя, диффы считает движок через git.

### OpenCode — `opencode run --format json`

| Родное событие / поле | Общее | Статус |
|---|---|---|
| `sessionID` первого события потока | `start` с `session_id` | однозначно (события «сессия создана» нет) |
| `type=text` + `part.text` | `message` с `text` | однозначно |
| `type=tool_use` + `part.id`, `part.tool`, `part.state.status=completed` | `tool` с `id: part.id`, `status: ok` — одно событие на вызов | однозначно |
| `part.tool`: `read` → `read`; `glob`, `grep` → `search`; `shell` → `shell`; `webfetch`, `websearch` → `web`; остальное → `other` | `tool.tool` | `read`, `glob`, `write`, `execute` — встретились; остальные предположительно |
| `part.state.input.path` / `.pattern` + `part.tool` | `tool.title` (`part.state.title` — только имя) | однозначно |
| `part.state.time.{start,end}` | `tool.ms = end − start` | однозначно |
| `part.state.output` | `tool.detail` | однозначно |
| `part.tool=execute`: `part.state.metadata.metadata.toolCalls[]` | вложенные вызовы: `search` → `search`, MCP → `tool: mcp`, прочие → по имени | по одному примеру, предположительно для остальных |
| `part.tool` ∈ `edit`, `write`, `patch`: `part.state.input.path` | `edit` с `file` | `write` встретился; `edit`, `patch` предположительно |
| `part.state.status` = ошибка, события начала вызова | `tool` с `status: error` / `running` | **не встретилось** |
| `step_finish` + `part.tokens` | `usage`: `input ← tokens.input`, `output ← tokens.output`, `cached ← tokens.cache.read` | однозначно; по одному на шаг |
| `step_finish` + `part.reason=stop` | `done` с `ok: true` | однозначно |

`add` / `del` для `edit` в потоке нет — считает движок через git. `model` — из аргументов адаптера. Ошибка в обоих потоках не встретилась; при обрыве потока без `done` адаптер выдаёт `error` сам.

## 5. Рабочие флаги для адаптеров

| Настройка | Codex 0.172.0 | OpenCode 2.3.2 |
|---|---|---|
| запуск | `codex exec` | `opencode run` |
| модель | `-m <модель>` | `--model <provider/model>` |
| read-only | `-s read-only` — **сам по себе не гарантия** (раздел 2, п. 6); нужен запрет выхода из песочницы: `-c approval_policy="never"` проверен в [10](10-spike-isolation.md) | агент с `permissions` из раздела 3, п. 4 (а) + `--agent reviewer`; пустой контекст — в [10](10-spike-isolation.md) |
| workspace-write | `-s workspace-write` | `--auto` |
| resume | `codex exec resume --json <thread_id> "<промпт>"`, каталог — cwd | `opencode run --session <sessionID> "<промпт>"` |
| схема | `--output-schema <файл>` | только промптом |
| финальное сообщение | `-o <файл>` (или последний `agent_message`) | последний `text` |
| поток событий | `--json` → stdout, JSONL | `--format json` → stdout, JSONL |
| каталог | `-C <dir>` (в `resume` отсутствует — cwd) | cwd |
| не оставлять сессию | `--ephemeral` | `--archived` |
| доставка промпта | аргумент или stdin с `-`; иначе закрывать stdin (`< /dev/null`) | аргумент (проверено 39 КБ), stdin без аргумента, `--file` для вложений |
| MCP | конфиг харнеса, переопределения `-c` | конфиг харнеса; права — `permissions` (`action: "<server>_<tool>"` или `"*"`) |
| cwd вне git | `--skip-git-repo-check` (по описанию флага, не проверено) | не требуется |

## 6. Расход и память

Замер: `/usr/bin/time -l` вокруг каждой команды. RSS — `maximum resident set size`, MiB.

| Запуск | real, с | user, с | RSS, МиБ | footprint, МБ |
|---|---|---|---|---|
| Codex c1 чтение файла | 12,9 | 3,32 | 267 | 77,5 |
| Codex c2 новая сессия | 7,5 | 3,63 | 251 | 74,6 |
| Codex c3 resume с пустым id | 10,6 | 4,13 | 267 | 86,4 |
| Codex c4 resume | 6,2 | 3,51 | 267 | 78,9 |
| Codex c5 схема | 8,4 | 3,49 | 271 | 73,7 |
| Codex c6 workspace-write | 15,0 | 3,78 | 234 | 72,9 |
| Codex c7 read-only, stdin | 27,3 | 3,85 | 267 | 73,1 |
| Codex c8 read-only, три проверки | 31,9 | 3,72 | 263 | 78,4 |
| OpenCode o1 чтение файла | 8,7 | 0,13 | 93 | 47,4 |
| OpenCode o2 новая сессия | 2,6 | 0,10 | 93 | 46,9 |
| OpenCode o3 resume | 2,0 | 0,10 | 93 | 46,9 |
| OpenCode o4 read-only агент | 8,5 | 0,14 | 96 | 46,5 |
| OpenCode o5 permissions | 45,9 | 0,36 | 96 | 46,8 |
| OpenCode o6 `--auto` | 18,4 | 0,22 | 95 | 46,7 |
| OpenCode o7 stdin + JSON | 6,3 | 0,14 | 96 | 46,3 |
| OpenCode o8 39 КБ + `--file` | 2,1 | 0,10 | 94 | 47,8 |

**Память.** Codex: отдельный процесс на запуск, 234–271 МиБ RSS с MCP-серверами пользовательского конфига. OpenCode: клиент 93–96 МиБ на запуск, но основная работа — в общем сервисе (220 → 304 МиБ за спайк, один на пользователя). При 18 ГБ памяти лимит параллельных запусков будет ограничивать не она.

**Токены.** Одна и та же задача «прочитай a.txt, посчитай строки»: Codex — 32 247 входных (27 264 из кэша) и 47 выходных; OpenCode — 9 968 входных + 8 960 из кэша и 47 выходных. Разница — в размере стартового контекста: у Codex около 15 000 токенов на тривиальный промпт, у агента `build` OpenCode около 9 000. Read-only агент OpenCode обходится в 1 248 на первом шаге — каталог инструментов урезан.

Всего за спайк: Codex ≈263 000 входных (210 000 из кэша), 659 выходных; OpenCode ≈70 400 входных (79 200 из кэша), 894 выходных, 4 056 reasoning.

## 7. Открытые вопросы и риски

**Блокирует шаг 1**

1. **Закрыто в [10](10-spike-isolation.md): с `approval_policy="never"` запись блокирует песочница.** Codex `-s read-only` сам по себе не гарантирует «только чтение».** В этом окружении read-only-агент изменил файл в домашнем каталоге. Две причины — автоодобрение выхода из песочницы из конфига пользователя и разрешённая запись в временные каталоги. Что сделать: проверить `-c approval_policy="never"` (или другой способ запретить эскалацию, не трогая конфиг) на каталоге вне `$TMPDIR`; решить, переопределяет ли адаптер `approval_policy` всегда. Пока не проверено, reviewer Codex нельзя считать изолированным.
2. **Форма блокировки в потоке Codex не поймана.** Отказ по сети выглядит как `status: "failed"` + `exit_code` + текст в `aggregated_output`; отказ по записи предположительно такой же, но не виден ни разу.
3. **Закрыто в [10](10-spike-isolation.md): файл hz через `OPENCODE_CONFIG` и `--standalone`.** Где хранить агента OpenCode.** Файл в `.opencode/agents/` внутри worktree попадёт в коммит: движок делает `git add -A` после writer. Варианты — глобальный `~/.config/opencode/agents/` (в спайке писать туда было нельзя), `.git/info/exclude` или подача конфига переменной окружения. Не проверено ни одного.

**Хрупкое**

4. **Resume у Codex с неверным id молча создаёт новую ветку** (rc=0). То же заявлено для `--session` в OpenCode. Адаптер обязан сверять id в первом событии с ожидаемым.
5. **В `codex exec` действует `approval_policy` из конфига пользователя.** У другого пользователя или после правки конфига поведение эскалаций изменится. Адаптеру нужно задавать политику явно.
6. **Узкие запреты в OpenCode не работают.** `deny` на `edit` и `shell` оставляет Code Mode и все MCP-инструменты, включая `playwright.browser_run_code_unsafe`. Работает только запрет всего со списком разрешённого. То же стоит сделать и для writer: сейчас `build` имеет доступ к Jira, GitLab и Grafana из глобального конфига.
7. **Не встретились события, которые адаптер обязан обработать:** у Codex — `file_change`, `mcp_tool_call`, `error`, `turn.failed`; у OpenCode — `tool_use` со статусом ошибки или `running`, инструменты `shell`, `edit`, `patch`. Их маппинг в разделе 4 — предположение. Проверить на шаге 2, на реальной задаче.
8. **Коды возврата при ошибке не сняты:** все 16 запусков вернули 0. Неизвестно, что печатает харнес при отказе модели или обрыве.

**Не проверено**

9. Что делает `opencode run` без `--auto`, когда право разрешается в `ask`: ждёт вечно, отклоняет или одобряет. От этого зависит, обязателен ли таймаут на запуск.
10. Нужен ли writer OpenCode `--auto` вообще — по документации базовая политика и так разрешает всё.
11. `--standalone` для OpenCode и память «настоящего» процесса с MCP-серверами в этом режиме.
12. Смысл `cached` в токенах: у Codex, похоже, входит в `input_tokens`, у OpenCode — нет. Для `meta.json` нужно знать точно.
13. `codex sandbox` как способ проверить политику без модели не подошёл: требует именованный профиль из `[permissions]` в конфиге (четыре попытки, все — ошибка до запуска команды, модель не вызывалась).
14. Поведение Codex при открытом незакрытом stdin — возможно зависание. Проверял только закрытый stdin и пайп с EOF.

**Прочее**

15. stderr Codex содержит шум: `Reading additional input from stdin...` и 1–2 строки `ERROR rmcp::transport::worker: … AuthRequired(...)` — один MCP-сервер из конфига требует OAuth. На `--json` в stdout не влияет, но смешивать потоки нельзя.
16. stdout обоих харнесов — чистый JSONL; stdout нужно сохранять в `raw.jsonl` как есть.
17. Имени модели нет ни в одном потоке — `start.model` берётся из аргументов адаптера.
18. Вывод `opencode run` без `--format json` не смотрел.
