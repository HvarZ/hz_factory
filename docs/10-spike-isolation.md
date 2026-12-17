# hz: спайк пустого контекста

Дата: 2026-12-08. Codex CLI 0.172.0, OpenCode 2.3.2. Вопрос один: как запустить reviewer в пустом контексте, не меняя рабочие конфигурации харнесов.

Ответ: у обоих харнесов — настройками одного запуска. Ни один файл в `~/.codex` и `~/.config/opencode` не создан и не изменён.

## Условия

| Что | Значение |
|---|---|
| Scratch | `~/.local/state/hz/spike/scratch` — git-репозиторий с одним файлом. Вне `$TMPDIR`: во временных каталогах песочница разрешает запись ([08](08-spike-adapters.md), раздел 2, п. 6) |
| Конфиги пользователя | читались только имена ключей, серверов и скиллов; значения не выводились |
| Вызовов модели | 11: 7 Codex, 4 OpenCode. Ещё два запуска Codex ушли на мою ошибку в кавычках, до модели не дошли |
| Без модели | около двадцати запусков `codex debug prompt-input`, `codex mcp list --json`, `opencode debug config`, `opencode debug agents` |

Инструмент, который сделал спайк дешёвым: `codex debug prompt-input "<текст>"` печатает то, что попало бы в запрос модели, — инструкции, скиллы, инструменты. Модель не вызывается, флаги `-c`, `--enable`, `--disable` действуют.

## Итог

| Вопрос | Codex | OpenCode |
|---|---|---|
| MCP выключается на один запуск | да | да |
| Скиллы и инструкции пользователя уходят | да, блок скиллов исчезает целиком | да |
| Только чтение | да: песочница блокирует запись, 4 запуска из 4 | да: у агента нет инструментов записи |
| Модель и провайдер пользователя остаются | да | да, провайдер `zai-coding-plan` |
| Стартовый контекст | инструкции Codex, без скиллов и MCP | 1 165 входных токенов на первом шаге |

## Codex

```
codex exec --json --ephemeral -s read-only -C <worktree>
  -c 'approval_policy="never"'
  -c 'mcp_servers={"<имя>"={enabled=false}, …}'
  -c 'skills.config=[{path="<…>/SKILL.md",enabled=false}, …]'
  --disable plugins --disable apps --disable hooks
```

| Флаг | Откуда берётся | Чем проверено |
|---|---|---|
| `-s read-only -c 'approval_policy="never"'` | константа адаптера | 4 запуска из 4: файл не создан |
| `mcp_servers` | имена серверов из `codex mcp list --json` | `mcp list` показывает `enabled: false`; модель отвечает «нет» на вопрос об инструментах Jira, GitLab, Grafana |
| `skills.config` | файлы `SKILL.md` из `~/.agents/skills` и `~/.codex/skills` | `debug prompt-input`: блока скиллов нет |
| `--disable plugins`, `--disable apps`, `--disable hooks` | константа адаптера | флаги есть в `codex features list`; эффект по наблюдению не проверен |

Факты:

- **Запись блокирует сама песочница.** В трёх запусках модель даже не пробовала писать. В четвёртом её заставили выполнить `touch x9.txt`: `touch: x9.txt: Operation not permitted`, файл не создан, обходного пути модель не нашла.
- **Как выглядит блокировка в потоке.** `item.completed` с `item.type=command_execution`, `status: "failed"`, `exit_code: 1`, текст отказа в `aggregated_output`. В [08](08-spike-adapters.md) это было открытым вопросом.
- **`skills.config` требует путь к файлу `SKILL.md`.** Каталог скилла и корень скиллов не работают. Отключены все 15 файлов: 9 из `~/.agents/skills`, 6 из `~/.codex/skills`.
- **Имена с двоеточием не адресуются точечной записью.** `-c 'mcp_servers."generic:jira".enabled=false'` даёт `invalid transport`. Работает общая таблица: `-c 'mcp_servers={"generic:jira"={enabled=false}}'`.
- **Пустая таблица ничего не отключает.** `-c 'mcp_servers={}'` сливается с конфигом без изменений.
- **Скиллы другими способами не выключаются.** Не дали эффекта: `skills.enabled=false`, `--disable skill_search`, `--enable skip_host_skill_discovery`, `--disable plugins`, `--disable apps`. `--enable omit_skill_descriptions` убирает описания, но оставляет имена.
- **Число входных токенов — не мера контекста.** Одинаковые запуски с разными промптами дали от 12 480 до 37 711 входных токенов. Годятся только `debug prompt-input` и ответ самой модели.

## OpenCode

```
OPENCODE_CONFIG=<файл hz> OPENCODE_DISABLE_CLAUDE_CODE_PROMPT=1 \
opencode run --standalone --format json --archived --agent hz-reviewer
```

Файл hz — обычный конфиг OpenCode: агент `hz-reviewer` с запретом всего, кроме `read`, `glob`, `grep`, и `mcp.servers.<имя>.enabled=false` на каждый сервер.

| Часть | Откуда | Чем проверено |
|---|---|---|
| агент `hz-reviewer` | пишет hz | `opencode debug agents --standalone` показывает агента |
| отключение MCP | имена из `opencode debug config`, ключ `info.mcp.servers` | первый шаг 1 165 токенов против 8 857 без отключения; модель сообщает, что инструментов Jira, GitLab, Grafana нет |
| `OPENCODE_DISABLE_CLAUDE_CODE_PROMPT=1` | константа адаптера | без него reviewer видел `~/.claude/CLAUDE.md`: слово «graphify» взял оттуда |
| `--standalone` | константа адаптера | без него настройки окружения игнорируются |

Факты:

- **Настройки окружения действуют только с `--standalone`.** Общий фоновый сервис конфигурацию уже загрузил и переменные не читает. Проверено на `opencode debug config`: с `--standalone` появляется новый источник, без него — нет.
- **Файл надёжнее, чем переменная с содержимым.** `OPENCODE_CONFIG` с путём к файлу регистрирует агента. `OPENCODE_CONFIG_CONTENT` в `debug config --standalone` источник добавляет, но агента в `debug agents` не принесло — причина не выяснялась.
- **Провайдер остаётся пользовательский.** `opencode session export` для запуска с файлом hz показывает `zai-coding-plan`.
- **Пустой каталог конфигурации не подходит.** `OPENCODE_CONFIG_DIR` на пустой каталог тоже даёт маленький контекст, но провайдер меняется на `opencode`, а список моделей — с 25 на 38.

## Строгие схемы

Первый настоящий запуск цикла на scratch-репозитории показал: `codex exec --output-schema` работает только со строгими схемами. Схема вердикта с необязательными полями дала `Invalid schema for response_format 'codex_output_schema'` и код возврата 1. Годится схема, где у каждого объекта перечислены все свойства в `required`, лишние запрещены, а необязательное выражается через `null`. `hz validate` теперь проверяет это заранее.

В том же прогоне оба reviewer — Codex и OpenCode — прошли путь до триажа и дали вердикты, проходящие схему: Codex за 31 с, OpenCode за 2 мин. OpenCode считает корнем проекта основной каталог репозитория, а не worktree, и читает `runs/`; промпт reviewer теперь прямо ограничивает его текущим каталогом и файлами задачи.

## Что осталось

- OpenCode: попытку записи под принуждением не делал. Писать агенту нечем: модель перечисляет только `glob`, `grep`, `read`, `skill`.
- Codex: эффект `--disable plugins`, `--disable apps`, `--disable hooks` подтверждён только существованием флагов.
- OpenCode: id модели не пишется ни в поток, ни в экспорт сессии, только провайдер. В `meta.json` попадёт то, что передано флагом `--model`.
