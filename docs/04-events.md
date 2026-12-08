# hz: единый стандарт событий

Пока шаг работает, нужно видеть, что происходит. Каждый харнес печатает свой поток событий, и они несовместимы. Стандарт такой: адаптер переводит родной поток в общий журнал, интерфейс знает только общий формат.

Скиллы тут не помогают: поток вырабатывает харнес на уровне вызовов инструментов, ниже промпта.

## Где хранится

На каждое выполнение шага — каталог `runs/<id>/nodes/<шаг>/r<круг>-<номер>/`:

| Файл | Что |
|---|---|
| `events.jsonl` | общий журнал, по событию в строке |
| `raw.jsonl` | родной поток харнеса без изменений |
| `prompt.md` | отправленный промпт |
| `output.json` | финальное сообщение по схеме |
| `meta.json` | аргументы запуска, каталог, начало, длительность, код возврата, id сессии, токены |

## События

Общая оболочка:

```json
{ "seq": 12, "ts": "2026-12-08T15:31:02+03:00", "node": "writer", "round": 2, "kind": "tool" }
```

| `kind` | Дополнительные поля | Что означает |
|---|---|---|
| `start` | `harness`, `model`, `session_id`, `argv` | шаг запущен |
| `message` | `text` | реплика агента |
| `tool` | `id`, `tool`, `title`, `status`, `ms`, `detail` | вызов инструмента |
| `edit` | `file`, `add`, `del` | правка файла |
| `usage` | `input`, `output`, `cached` | токены за ход |
| `note` | `text` | сообщение движка |
| `done` | `ok`, `ms` | шаг завершён |
| `error` | `message` | ошибка |

Для `tool`:

- `tool`: `shell`, `read`, `search`, `mcp`, `web`, `other`;
- `title`: команда или «инструмент · объект», например `jira.get_issue · SUP-123`;
- `status`: `running`, `ok`, `error`;
- `detail`: хвост вывода, до 2000 символов.

Вызов начинается событием с `status: running` и заканчивается событием с тем же `id` и итоговым статусом. Если родной поток сообщает только о завершённых вызовах, адаптер выдаёт одно событие.

## Правила адаптера

- Родной поток сохраняется целиком, что бы ни случилось.
- Неизвестный тип события пропускается и не считается ошибкой.
- Ошибка разбора — событие `error`, разбор продолжается.
- События пишутся по мере поступления, интерфейс читает хвост.
- Имени модели нет ни в одном родном потоке: `start.model` адаптер берёт из своих аргументов.
- Поток ошибок харнеса не смешивается с stdout: в stderr у Codex идёт служебный шум.

## Как выглядит в интерфейсе

Лента — вертикальный список. Инструменты — строки с глифом (`✓` готово, `▲` работает с пульсом, `✕` ошибка), разворачиваются в хвост вывода. Реплики — текстом. Правки — чипами файлов с `+N −M`.

## Перевод родных потоков

Форматы Codex и OpenCode сняты в спайке адаптеров — [08-spike-adapters.md](08-spike-adapters.md). Пометка «не встретилось» означает, что маппинг верен по документации, но в спайке события не было.

### Codex 0.172 — `codex exec --json`

stdout — чистый JSONL. В потоке нет ни временных меток, ни имени модели: `ts` адаптер ставит сам по моменту прихода строки.

| Родное событие / поле | Общее |
|---|---|
| `thread.started.thread_id` | `start` с `session_id` |
| `item.completed`, `item.type=agent_message`, `item.text` | `message` |
| `item.started`, `item.type=command_execution`, `item.id`, `item.command` | `tool`: `tool: shell`, `status: running`, `title: item.command` |
| `item.completed`, `item.type=command_execution`, `item.exit_code`, `item.status`, `item.aggregated_output` | `tool` с тем же `id`: код возврата 0 → `ok`, иначе `error`; `ms` — по времени между `started` и `completed` |
| `item.type=file_change` | `edit` по каждому файлу. Не встретилось: агент писал файлы через shell |
| `item.type=mcp_tool_call` | `tool` с `tool: mcp`. Не встретилось |
| `item.type=reasoning` | пропускается. Не встретилось |
| `turn.completed.usage`: `input_tokens`, `cached_input_tokens`, `output_tokens` | `usage` |

`command_execution` всегда приходит парой `item.started` / `item.completed` с одним `item.id`. Финальное сообщение — последний `agent_message` или файл `-o`.

### OpenCode 2.3 — `opencode run --format json`

| Родное событие / поле | Общее |
|---|---|
| `sessionID` первого события потока | `start` с `session_id`; отдельного события «сессия создана» нет |
| `type=text`, `part.text` | `message` |
| `type=tool_use`, `part.id`, `part.tool`, `part.state.status=completed` | `tool`: одно событие на вызов, `status: ok` |
| `part.tool`: `read` → `read`, `glob` и `grep` → `search`, `shell` → `shell`, `webfetch` и `websearch` → `web`, остальное → `other` | `tool.tool` |
| `part.state.input.path` или `.pattern` вместе с `part.tool` | `tool.title`; в `part.state.title` лежит только имя инструмента |
| `part.state.time.start`, `.end` | `tool.ms = end − start` |
| `part.state.output` | `tool.detail` |
| `part.tool=execute`: `part.state.metadata.metadata.toolCalls[]` | вложенные вызовы режима Code Mode: поиск → `search`, MCP → `tool: mcp`. Один пример |
| `part.tool` из `edit`, `write`, `patch`, `part.state.input.path` | `edit` с `file`. Встретился только `write` |
| `step_finish`, `part.tokens`: `input`, `output`, `reasoning`, `cache.read`, `part.cost` | `usage`; по одному событию на шаг модели, в `meta.json` суммируется |

Статусы ошибки и начала вызова в потоке OpenCode не встретились: поток даёт одно событие на завершённый вызов. Счётчиков строк у правок нет — `add` и `del` считает движок через git.

### Claude Code — `claude -p --output-format stream-json`

Не проверялся. Ожидается: `system/init` с id сессии → `start`; блоки `text` → `message`; `tool_use` → `tool` со `status: running`; `tool_result` → итоговый статус; `result` → `usage` и `done`.

## Что осталось проверить на реальной задаче

- События, которые адаптер обязан обработать, но которые не встретились в спайке.
- Коды возврата харнесов при отказе модели или обрыве: все запуски спайка вернули 0.
- Как выглядит блокировка записи в потоке Codex.
