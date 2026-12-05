# ezh — TUI IDE: описание проекта и архитектура

> Название: **ezh** (ёж: тихо шуршит в фоне, как агенты в отключённой сессии). Бинарь `ezh`, папка `~/.ezh`. Лицензия Apache-2.0.
> Статус: M0–M10 реализованы. Встроенного дефолтного агента нет, но пользователь может настроить свой; явная команда имеет приоритет. Claude IDE — opt-in. LSP-серверы и грамматики не вшиты в бинарь. Язык — Go (см. раздел 2).

## 1. Цели

| # | Требование | Как понимаем |
|---|---|---|
| 1 | Основа — vim + IntelliJ IDEA | Модальное редактирование vim (motions, text objects, операторы, `.`, макросы, регистры) + «IDE-слой» IDEA: дерево проекта, вкладки, tool windows, Search Everywhere, Find Action, рефакторинги, changelists |
| 2 | TUI, запуск из консоли | Один бинарь, работает в любом терминале, по SSH, внутри tmux |
| 3 | Небольшой вес | Бинарь ≤ 15 МБ, RAM в простое ≤ 50 МБ, холодный старт ≤ 50 мс. Грамматики и языковые серверы не вшиты, а скачиваются по требованию |
| 4 | Плагины из git | `ezh plugin add github.com/user/repo@v1.2`, версия закрепляется по SHA в lock-файле |
| 5 | LSP | Полноценный клиент: completion, hover, goto, references, rename, code actions, format, diagnostics, inlay hints, semantic tokens |
| 6 | Удобный git | Gutter-метки, stage/revert ханков, inline blame, окно коммита, лог с графом, 3-way merge, ветки, worktrees |
| 7 | Клавиатура **и** мышь | Всё доступно с клавиатуры, мышь — полноценный второй способ ввода, а не довесок |
| 8 | **Интеграция с ИИ-агентами** | IDE можно увести в фон (detach), а агенты продолжают работать с ней через API: читать и править буферы, спрашивать LSP, запускать задачи, работать с git |
| 9 | **Компактная установка** | Конфиги, плагины, грамматики, LSP-серверы и состояние лежат в одной папке `~/.ezh` (или в `$EZH_HOME`), на систему ничего не разбрасывается (раздел 11) |

Не цели (на первое время): GUI, собственный язык конфигурации, совместимость с vimscript и плагинами Neovim, **нативная Windows** (поддерживаем только macOS и Linux; на Windows — через WSL).

## 2. Язык и стек: Go

**Решение: Go.** Причины: автор пишет на Go профессионально; сборка занимает секунды, и в папке проекта не копятся гигабайты артефактов, как `target/` у Rust; горутины естественно ложатся на LSP, git, агентов и клиентские сокеты; для сокетов и JSON-RPC почти всё есть в стандартной библиотеке.
Отклонены: Rust (долгая сборка, `target/` на гигабайты), Zig (язык до 1.0, библиотек мало), C/C++ (слишком долго).

### 2.1 Библиотеки

| Задача | Выбор | Комментарий |
|---|---|---|
| Терминал (ввод, мышь, вывод) | `github.com/gdamore/tcell/v2` | Только в клиенте. Bubbletea не берём: Elm-архитектура плохо сочетается с отрисовкой на сервере и большим изменяемым состоянием редактора |
| Виджеты и раскладка | свой пакет `ui` поверх буфера ячеек | Сервер рисует в `CellBuffer`, считает дифф и шлёт его клиенту |
| Текстовый буфер | своя **piece table** (как в VS Code) | Простая, дешёвые неизменяемые снимки для фоновых читателей (LSP, tree-sitter, агенты) |
| Подсветка и text objects | `github.com/tree-sitter/go-tree-sitter` (cgo) | Грамматики — `.dylib` / `.so`, загружаются в рантайме. Есть build tag `notreesitter`: сборка на чистом Go с regex-подсветкой |
| LSP | `go.lsp.dev/protocol` или свои типы, сгенерированные из `metaModel.json` спецификации | Транспорт — свой JSON-RPC поверх stdio |
| JSON-RPC (Core API) | свой лёгкий пакет `rpc` или `golang.org/x/exp/jsonrpc2` | Один транспорт для TUI-клиента, агентов и process-плагинов |
| MCP | официальный `github.com/modelcontextprotocol/go-sdk` | Для команды `ezh mcp` |
| ACP | своя реализация по спецификации | Протокол небольшой: JSON-RPC поверх stdio |
| Git | `git` CLI (`status --porcelain=v2 -z`, `diff`, `log`, `blame --porcelain`, `show`) | CLI даёт хуки, подпись и credential helpers; go-git не понадобился |
| PTY и эмулятор терминала | `github.com/creack/pty` + разбор VT (`vt10x` или свой) | Для терминальных панелей и агентов в них |
| Lua-плагины | `github.com/yuin/gopher-lua` | Lua 5.1 на чистом Go, без cgo, легко ограничить доступ к API |
| Конфиги | `github.com/pelletier/go-toml/v2` | |
| Слежение за файлами | `github.com/fsnotify/fsnotify` | Внешние изменения файлов, в том числе от агентов, которые пишут на диск напрямую |
| Нечёткий поиск | свой (алгоритм как в fzf) | Search Everywhere |

### 2.2 Структура модуля

```
cmd/ezh/          # main: разбор CLI, выбор режима (client / serve / mcp / plugin …)
internal/
  proto/            # протокол клиент↔сервер: ввод, диффы ячеек, версии
  rpc/              # JSON-RPC 2.0: транспорт, регистрация методов, подписки
  server/           # сессия, сокет, клиенты, цикл ядра
  client/           # тонкий TUI-клиент на tcell
  core/             # состояние редактора: буферы, окна, команды, события
  buffer/           # piece table, снимки, версии, авторство правок
  undo/             # undo-дерево и его сохранение на диск
  edit/             # ядро редактирования на выделениях: motions, text objects, регистры, операторы, undo
  vim/              # две раскладки поверх edit: vim и select (Helix-подобная)
  keymap/           # раскладки, лидер, чорды, kitty keyboard protocol
  ui/               # виджеты, раскладка, CellBuffer, дифф
  syntax/           # tree-sitter + regex-подсветка, text objects
  lsp/              # клиент LSP, менеджер серверов
  dap/              # клиент Debug Adapter Protocol
  git/              # обёртки над CLI и go-git, модели ханков
  merge/            # разбор конфликтных маркеров и представления ours/result/theirs
  term/             # PTY, VT-эмулятор, терминальные панели
  task/             # TaskRunner
  agent/            # AgentHub, политики, changeset, журнал
  mcp/  acp/        # мосты для агентов
  plugin/           # установка из git, lock-файл, Lua-хост, process-хост
  remote/           # SSH-транспорт для удалённых сессий
  config/           # загрузка TOML и значения по умолчанию
```

## 3. Ключевая идея: клиент–сервер

Всё состояние живёт в **сервере** (сессии), TUI — лишь один из **клиентов**. Модель как у tmux и Kakoune.

```
                    ┌──────────────────────── ezh server (сессия "myproj") ────────────────────────┐
  TUI-клиент  ◄────►│                                                                                │
  (человек)         │  Core API (JSON-RPC 2.0 поверх Unix-сокета)                                    │
                    │      │                                                                         │
  TUI-клиент #2 ◄──►│      ├── BufferStore    — rope-буферы, undo-дерево, версии, авторство правок   │
  (по SSH)          │      ├── UiState        — раскладка, вкладки, курсоры отдельно для каждого клиента │
                    │      ├── LspManager     — процессы языковых серверов                           │
  MCP-мост    ◄────►│      ├── GitService     — статус, диффы, blame, операции                       │
  (Claude Code,     │      ├── TerminalMgr    — PTY-панели (в т.ч. с агентами)                       │
   Codex, …)        │      ├── TaskRunner     — сборка, тесты, линтеры                               │
                    │      ├── PluginHost     — Lua-плагины + процессные плагины                     │
  ACP-агенты  ◄────►│      └── AgentHub       — сессии агентов, права, ревью их правок               │
                    └────────────────────────────────────────────────────────────────────────────────┘
```

Следствия:
- **Detach/attach.** `Ctrl-q d` (или `:detach`) закрывает TUI, сервер продолжает работать: LSP индексирует, задачи идут, агенты правят код. `ezh attach` возвращает всё как было.
- **Несколько клиентов одновременно:** человек в TUI, второй человек по SSH, три агента через API — все видят одни и те же буферы. Пока у сессии общие активная вкладка, курсор и раскладка (клиенты ведут себя как зрители tmux); вкладки хранят собственные документ, keymap и прокрутку, но раздельное UI-состояние на клиента остаётся будущей работой.
- **Headless-режим:** `ezh serve --headless` — сервер без TUI, например на удалённой машине или в CI, куда подключаются только агенты.
- **Сессия переживает падение клиента** (закрыли вкладку терминала — ничего не потеряно).
- **Тонкий клиент.** Сервер считает UI отдельно для каждого клиента (под его размер окна) и шлёт диффы ячеек; клиент только рисует и пересылает ввод. Так проще attach откуда угодно, и клиенту не нужны LSP и git.

Единый принцип: **TUI, агенты и процессные плагины ходят через один и тот же Core API.** Всё, что может человек, может и агент (с учётом прав), и наоборот.

## 4. Интеграция с ИИ-агентами (главный фокус)

### 4.1 Способы подключения

0. **IDE-протокол Claude Code (M2, opt-in).** `internal/agent/ide.go` поднимает WebSocket MCP-сервер (subprotocol `mcp`) только на `127.0.0.1` со случайным 128-битным токеном в заголовке `x-claude-code-ide-authorization`. Lock-файл пишется атомарно в `$CLAUDE_CONFIG_DIR/ide/` или `~/.claude/ide/`. Реализованы `openFile`, `openDiff`, текущее/последнее выделение и `selection_changed`, открытые редакторы, workspace, dirty/save, `close_tab`, `closeAllDiffTabs` и `getDiagnostics` (диагностики текущего LSP, сгруппированные по URI). Позиции выделения 0-based, колонка — UTF-8 byte offset, конец exclusive. Агенту передаются `ENABLE_IDE_INTEGRATION=true` и `CLAUDE_CODE_SSE_PORT`. Этот bridge нужен только для Claude и по умолчанию выключен.

1. **IDE как MCP-сервер.** `ezh mcp --session myproj` — stdio-мост к сокету сессии на официальном Go SDK для любого MCP-совместимого агента. Доступны инструменты `session_info`, `buffer_list`, `buffer_read`, `buffer_edit`, `buffer_save`, `ui_reveal`, `diagnostics_get`, `lsp_hover`, `lsp_definition`, `lsp_references`, `lsp_rename`, `lsp_code_actions` и `lsp_apply_code_action`. `ezh mcp config --session myproj` печатает сниппет, но не меняет конфиг агента. Например, его можно добавить в `~/.kimi-code/mcp.json` или `$KIMI_CODE_HOME/mcp.json`; Kimi подключает новые серверы при создании сессии.
2. **IDE как ACP-клиент (M6, реализован).** `ezh agent acp --session myproj -- kimi acp` (из редактора — `:agent acp -- kimi acp`) запускает ACP-агента, создаёт сессию в рабочем каталоге и открывает чат-окно. `internal/acp` реализует JSON-RPC 2.0 поверх stdio: `initialize`, `session/new`, `session/prompt`, `session/cancel`, `session/update` (текст, reasoning, tool calls, план) и `session/request_permission`. Разрешения показываются в общем окне approvals: `y` выбирает первый `allow_*`, `n` — первый `reject_*`, `Ctrl-c` отменяет ход и отвечает `cancelled`. Клиент не рекламирует `fs/*` и `terminal/*`: агент работает с файлами своего `cwd` сам, а ezh владеет только чатом и правами. `Ctrl-q d` отключает TUI, агент продолжает работать; `:agent show <id>` или `ezh agent show <id>` снова открывает чат.
3. **Любой агент в PTY-панели (M2, тайлинг в M3).** `ezh agent run [--session s] [--no-attach] [--worktree branch] -- <command> [args...]` запускает явно указанную команду, будь то `kimi`, `opencode`, `pi`, `claude`, `codex` или другой CLI; из самого редактора то же делают `:agent [run] [--] <command>`, `:agent list`, `:agent show <id>` и `:agent close <id>`. Встроенного дефолта нет, но `[agents] default = ["command", "args..."]` задаёт команду для `ezh agent run` и `:agent run` без аргументов; явная команда всегда имеет приоритет. `internal/term` использует `creack/pty` и `vt10x`; ядро получает только неизменяемые снимки экрана. Панель принадлежит серверу и продолжает работать после detach, лог пишется в `state/agents/`, окружение содержит `EZH_SESSION`. `F10` возвращает фокус редактору, оставляя панели видимыми; `Ctrl-q a` скрывает сфокусированную панель, `Ctrl-q i` переключает видимые панели, `Ctrl-q d` отключает клиента. `Space i` из редактора фокусирует или циклит видимые панели, а при их отсутствии открывает список агентов. Клиент нормализует Ctrl+буквы и команды `a`/`d`/`i`, набранные в русской раскладке. Когда процесс завершается, фокус возвращается редактору, код выхода пишется в строку сообщений, а финальный экран остаётся в видимой панели; клиент `ezh agent run` отключается обратно в shell, а `ezh agent show` может снова показать финальный экран. `ezh agent list/show/close` управляют процессами, а `ezh ls` показывает число работающих агентов, включая ACP.

### 4.2 Инструменты Core API для агентов

| Группа | Методы (примеры) |
|---|---|
| Буферы | `buffer.list`, `buffer.read(range)`, `buffer.edit(version, edits[])`, `buffer.open`, `buffer.save` |
| Навигация по коду | `lsp.definition`, `lsp.references`, `lsp.hover`, `lsp.symbols`, `lsp.workspaceSymbols`, `lsp.rename`, `lsp.codeActions` |
| Диагностика | `diagnostics.get(file?)`, подписка `diagnostics.changed` |
| Поиск | `search.text(regex, glob)`, `search.files(fuzzy)`, `treesitter.query` |
| Git | `git.status`, `git.diff`, `git.stage(hunk)`, `git.commit`, `git.worktree.create` |
| Задачи | `task.run("test")`, `task.output`, подписка `task.finished` |
| Отладка | `debug.status`, `debug.breakpoints`, `debug.start/stop/continue/step`, `debug.stack/variables/evaluate`, подписка `debug.changed` |
| UI (мягко) | `ui.notify`, `ui.reveal(file, line)`, `ui.ask(question, options)` — спросить человека, когда он вернётся |
| События | `events.subscribe([...])`: сохранение файла, смена ветки, новая диагностика |

Плюс у агента есть то, чего нет у работы «просто с файлами»: **несохранённое состояние буферов, живые диагностики LSP после каждой правки и семантический rename**.

### 4.3 Как агент правит код

- **Версионированные правки (M1).** `buffer.edit` принимает версию документа (как LSP). Если человек уже изменил этот участок, правка отклоняется со свежим содержимым, а не перетирает чужое.
- **Два режима на агента (M6, реализован для MCP).**
  - `propose` (по умолчанию) — каждая правка всё равно применяется к буферу сразу (версионированно), но перед первой правкой файла запоминается baseline, и `:agent review [id]` открывает накопленный **changeset** как ревью-дифф. `y`/`n` принимают или откатывают ханк, `]h`/`[h` ходят по ханкам, `Y`/`N` — весь файл, `Ctrl-s` сохраняет буфер, `q` закрывает окно. Принятие ханка сдвигает baseline, откат возвращает текст из baseline; когда файл снова совпал с baseline, changeset закрывается сам.
  - `direct` — правки применяются сразу; отдельные undo-группы с меткой агента остаются следующим шагом.
- **Авторство.** Правки через Core API помечаются `AuthorAgent`; MCP-соединение с `--agent <name>` (или `EZH_AGENT_ID`) даёт автору `agent:<name>`, Claude IDE diff — `agent:claude`, ACP-сессии — `agent:<id>`.
- **Изоляция через worktree (M6, реализован).** `ezh agent run --worktree feature-x -- kimi` или `:agent run --worktree feature-x -- kimi` создаёт ветку `feature-x` и worktree под `$EZH_HOME/state/worktrees/<session>/<name>`, запускает агента там и оставляет ветку после выхода. То же делает `ezh agent acp --worktree ...` / `:agent acp --worktree ...`. Человек ревьюит результат как обычную ветку (`git diff main...feature-x`), а основная рабочая копия не переключается.

В M2 `openDiff` реализует только один файл и один видимый diff на сессию: открытие нового ревью отклоняет прежние, а old/new path должен относиться к текущему буферу. До решения пользователя буфер не меняется; `y` применяет весь новый текст отдельной agent undo-группой, сохраняет файл и отвечает `FILE_SAVED`, `n` отвечает `DIFF_REJECTED`. Если версия буфера изменилась, принятие отклоняется, а diff остаётся открытым с ошибкой. `Ctrl-q d` отключает клиент, не завершая ревью. Этот протокол относится только к opt-in Claude bridge; MCP-правки агентов в M2 применяются сразу и версионируются.

### 4.4 Права и безопасность

В M2 секция `[agents]` позволяет настроить дефолтную команду с аргументами и включить необязательный Claude IDE bridge. По умолчанию `default` пуст, а `claude_ide = false`:

```toml
[agents]
default = ["kimi", "--continue"]
claude_ide = true
```

Политика (M6) задаётся для всех MCP/ACP-агентов в `config.toml` и переопределяется проектом в `.ezh.toml`:

```toml
[agents]
mode = "propose"
allow = ["buffer.read", "lsp.*", "diagnostics.*", "search.*", "git.status", "git.diff"]
ask   = ["buffer.edit", "task.run", "git.stage"]
deny  = ["git.push", "git.commit"]

[agents.policies.kimi]
mode = "direct"
allow = ["*"]
deny  = ["git.push"]
```

`allow`/`ask`/`deny` — методы Core API (`*` и `namespace.*` тоже работают). `deny` важнее `ask`, `ask` важнее `allow`; если задан хотя бы один список, метод вне всех списков запрещён. Отсутствующий `mode` означает `propose`. Политика выбирается по идентичности соединения: `ezh mcp --agent kimi` (или `EZH_AGENT_ID`), у ACP — `kimi-acp-1`; без `--agent` MCP-соединение называется `mcp`. TUI и CLI-клиенты политикой не ограничены.

Запросы из `ask` во время detach копятся в очереди и показываются при attach окном «Agents waiting (n)»; `y` разрешает, `n` запрещает, `Ctrl-q d` отключает клиент. `ui.ask` агента использует похожую очередь вопросов с вариантами ответа (Enter, `1..9`, Esc — отмена). Оба окна переживают detach.

### 4.5 Работа «в фоне»

- Индикатор в статус-баре: `⚙ 2 agents · 1 waiting`; считаются PTY- и ACP-агенты.
- Системное уведомление (macOS `osascript`, Linux `notify-send`), когда агент закончил, ждёт разрешения или задаёт вопрос, — даже когда клиент отключён. Отправка идёт в отдельной горутине и никогда не блокирует агента.
- `ezh ls` показывает число работающих агентов в сессии; `ezh agent list/show/close` и `:agent list/show/close` управляют ими. `ezh agent show <id>` для ACP снова открывает чат.
- Задачи из `.ezh.toml` (`[tasks.test] command = ["go", "test", "./..."]`) запускаются `:task run <name>` и MCP-инструментом `task_run`; `task.output` отдаёт хвост вывода, `task.finished` приходит подписчикам. Процессы принадлежат серверу и переживают detach.
- Журнал действий агента: MCP-запросы, разрешения и ACP-сессии пишутся в `state/agents/<id>.jsonl`; `:agent log <id>` открывает его как scratch-буфер. PTY-транскрипт остаётся отдельным сырым логом.

## 5. Редактор

- **Буфер:** piece table с неизменяемыми снимками, undo-**дерево** с сохранением на диск, CRLF/LF, большие файлы (> 100 МБ) открываются в режиме только для чтения без подсветки.
- **Синтаксис:** в M3 реализована подсветка tree-sitter, включая многострочные комментарии и строки. Грамматики скачиваются и компилируются по требованию (`ezh grammar fetch rust`), загружаются как динамические библиотеки и не вшиваются в бинарь. При отсутствии или ошибке грамматики, а также в сборке `notreesitter` работает regex-подсветка. Синтаксические text objects (`af` / `if`, `ac`), fold, structure view и sticky-заголовки остаются следующими этапами.
- **Модель редактирования — две раскладки на одном ядре.** Внутри ядро работает с **выделениями**, как Kakoune: курсор — это выделение шириной в один символ, мультикурсор — это несколько выделений. Поверх ядра две раскладки, переключаются в `[editor] keys = "vim" | "select"`:
  - `vim` (по умолчанию) — сначала действие, потом объект: `dw`, `ci"`. Оператор ждёт motion, ядро превращает пару в «выделить по motion → применить оператор»;
  - `select` (в духе Helix/Kakoune) — сначала выделение, потом действие: `wd`. Выделение всегда видно до применения.
  Motions, text objects, операторы, регистры и undo общие, а раскладки — это только таблицы клавиш и немного логики режима ожидания. Тесты прогоняются для обеих раскладок на одном наборе сценариев («начальный текст + клавиши → ожидаемый текст»). IDE-слой (`Space`-лидер) и мышь в обеих раскладках одинаковые.
- **Vim-слой:** режимы Normal / Insert / Visual / Visual-Line / Visual-Block / Command / Replace, операторы и motions, `.`, макросы, регистры, марки, `:s`, `:g`, мультикурсоры (`Ctrl-n` как в vim-visual-multi).
- **IDEA-слой** (лидер — `Space`):
  - `Space Space` — Search Everywhere: в M3 нечёткий поиск по файлам проекта и действиям; символы и настройки добавятся вместе с расширением палитры (M4 использует LSP для definition/references, а не для индекса символов). Двойной Shift в терминале надёжно не ловится, поэтому вместо него `Space Space`;
  - `Space a` — Find Action (палитра доступных команд);
  - `Space d` — Go to Definition, `Space r` — Find References, `K` — hover, `Space n` — rename, `Space c` — code actions (`Alt-Enter`), `Space f` — format, `Space p` — problems;
  - `Space g` — git-меню (M5), `Space e` — дерево проекта (M3), `Space t` — терминал, `Space i` — фокус на агентах или их список (M3);
  - `F1` или `Space ?` — компактная quick reference поверх редактора (фильтр по описанию, `Enter`/`Esc` закрывает); `:help [topic]` открывает полный help-буфер в scratch-вкладке, закрывается `:q`;
  - `Alt-Enter` — quick fix (code actions под курсором), как в IDEA.
- **Клавиатура:** kitty keyboard protocol, где он доступен (различает `Ctrl-i` и `Tab`, ловит `Ctrl-Shift-…`), с откатом на legacy-режим.

## 6. Мышь

Включается SGR-режим (1006) и режим отслеживания движения (1003, для hover):

| Действие | Результат |
|---|---|
| Клик в тексте | Курсор, Normal mode |
| Drag | Visual-выделение (с `Alt` — блочное) |
| Двойной / тройной клик | Слово / строка |
| Колесо | Скролл под курсором мыши, а не в активной панели |
| Клик по вкладке / дереву / пункту меню | Как в GUI; средняя кнопка закрывает вкладку |
| Правый клик | Контекстное меню (Go to, Find usages, Rename, Git blame…) |
| `Ctrl`+клик | Go to definition |
| Hover | Тултип LSP hover или диагностика |
| Клик в gutter | Меню ханка: stage / revert / показать дифф |
| Drag по границе панели | Изменение размера сплита |

`:set mouse=off` или `Shift`+drag — отдать мышь терминалу для нативного выделения текста.

В M3 реализованы клик, drag, двойной и тройной клик, колесо, вкладки, дерево проекта, палитры, контекстное меню и изменение размеров сплитов мышью. В M4 контекстное меню получило definition, references, code actions, rename, format и problems. Команды git появятся в M5. Колесо, как в IDE, не двигает курсор: следующая клавиша возвращает экран к нему. Клик в режиме вставки только переносит точку вставки и не выходит из режима. Отключить захват мыши: `[editor] mouse = false`.

## 7. Раскладка UI (в духе IDEA)

```
┌ Project ──────┬ main.rs  lib.rs ×  agent: claude-1 (review) ┬ Structure ──┐
│ ▾ src         │  12 │ fn main() {                            │ ƒ main      │
│   main.rs   M │  13 │+    let cfg = Config::load()?;         │ ƒ run       │
│   lib.rs      │  14 │~    run(cfg)                           │ ◇ Config    │
│ ▸ tests       │  15 │ }                                      │             │
├───────────────┴────────────────────────────────────────────────┴─────────────┤
│ Terminal │ Problems (3) │ Git │ Tasks │ Agents                                │
│ $ cargo test   ...                                                            │
├───────────────────────────────────────────────────────────────────────────────┤
│ NORMAL  main.rs  rust-analyzer ✓  ⎇ main +2 ~1   ⚙ 1 agent waiting   13:5    │
└───────────────────────────────────────────────────────────────────────────────┘
```

В следующих этапах общие tool windows будут сворачиваться (`Space 1..9`), а раскладка — сохраняться для каждого проекта. В M3 уже есть вкладки (`:tabnew`, `:tabnext`, `:tabprev`, `:tabclose`; `gt`/`gT` листают их из Normal mode), вертикальные сплиты (`:vsplit [file]`, `:only`, `Ctrl-w h/l/w/c`), дерево проекта и палитры.

**Тайлинг редактора и агентов (M3, реализован).** `:agent tile left|right|top|bottom` размещает все видимые PTY-панели у выбранной стороны редактора; несколько панелей делят эту область. `:agent resize <cells>` меняет её ширину или высоту на указанное число ячеек, границу можно также тянуть мышью. `:agent hide` скрывает сфокусированную панель без остановки процесса, `:agent focus` возвращает фокус активному агенту. `:agent full` (или `Ctrl-q f` в панели) разворачивает сфокусированную PTY-панель на весь экран, повторная команда возвращает тайлинг; в развёрнутом виде панель получает полный размер PTY. Код и чат/терминал агента видны и обновляются одновременно. Колесо мыши над панелью прокручивает локальный scrollback, а если приложение включило mouse reporting (`1000`/`1002`/`1003`, SGR `1006`), событие уходит приложению: у полноэкранных TUI в alternate screen собственной истории нет, и прокрутка его транскрипта — единственная доступная. `F10` оставляет панели на экране, но передаёт клавиши редактору, а развёрнутую панель возвращает в тайлинг; `Space i` и `Ctrl-q i` переключают фокус между панелями, `Ctrl-q a` скрывает текущую панель. `:agent close <id>` останавливает процесс и убирает его панель независимо от того, где фокус: освободившееся место сразу возвращается редактору. Размеры всех видимых PTY синхронизируются вне core-горутины.

## 8. LSP и DAP

- Секция `[languages]` в `config.toml`: язык → `extensions`, `root_markers`, `command`, `language_id`, `settings`. Пользователь может переопределить только команду — остальные поля наследуются из встроенных дефолтов. Встроенные языки: `go` (gopls), `rust` (rust-analyzer), `python` (pyright-langserver), `javascript`/`typescript`/`tsx` (typescript-language-server), `json` (vscode-json-language-server), `c`/`cpp` (clangd), `lua` (lua-language-server). Путь `$EZH_HOME/lsp/bin` проверяется раньше `PATH`.
- Один процесс сервера на пару «язык × корень workspace», ленивый старт при открытии первого файла. Корень ищется по маркерам (`go.mod`, `Cargo.toml`, `package.json`, `.git`, …) вверх от файла.
- В M4 реализованы диагностика (gutter-маркеры, подчёркивание, счётчик `E/W` в статусе, палитра `:problems`), completion (`Ctrl-Space`/`Ctrl-X` в insert, `Tab` принимает), hover (`K`/`:hover`), definition (`Space d`/`:definition`), references (`Space r`/`:references`), rename (`Space n`/`:rename <new>`), code actions (`Space c`/`Alt-Enter`/`:codeaction`) и форматирование (`Space f`/`:format`). `Space p` открывает список проблем.
- Диагностика отдаётся агентам через `lsp.diagnostics` и событие `diagnostics.changed`; definition/references/hover/rename/code actions доступны через `lsp.*` Core API и MCP-инструменты `diagnostics_get`, `lsp_hover`, `lsp_definition`, `lsp_references`, `lsp_rename`, `lsp_code_actions`, `lsp_apply_code_action`.
- Правки форматирования, rename и code actions применяются к открытым буферам одной undo-группой; закрытые файлы обновляются атомарной заменой на диске. Если версия буфера изменилась за время запроса, правка отклоняется.
- Позиции LSP (UTF-16) переводятся в байтовые смещения и обратно; протокол — `Content-Length`-фрейминг JSON-RPC 2.0 поверх stdio. Изменения документа отправляются одним инкрементальным диапазоном.
- `ezh lsp install <name>` ставит сервер в `$EZH_HOME/lsp`: `gopls` через `go install`, npm-серверы через `npm --prefix`, `rust-analyzer` скачивается с GitHub Releases. Кэш и `TMPDIR` тоже находятся внутри `EZH_HOME`; глобальные установки не используются. `ezh lsp status` печатает настроенные команды.
- Следующие этапы: symbols/workspace symbols, signature help, inlay hints, semantic tokens, call hierarchy, background/incremental parsing of larger files.

### 8.1 DAP-отладчик (M8, реализован)

- Секция `[debuggers.<name>]`: `extensions`, `command`, `transport` (`stdio` или `tcp`), `request` (`launch` или `attach`), `launch` и `attach` — аргументы адаптера. Встроен только Go: `dlv dap`, TCP, `mode = "debug"`, `program = "${fileDir}"`. В аргументах раскрываются `${file}`, `${fileDir}` и `${workspace}`; `:debug start <program>` переопределяет `program`. Остальные языки добавляются в config.toml (например, `python3 -m debugpy.adapter` по stdio).
- `internal/dap` — транспорт (Content-Length JSON), запросы, события и типизированные обёртки. Последовательность старта: `initialize` → `launch`/`attach` → ожидание `initialized` → `setBreakpoints` для каждого файла → `configurationDone` → ответ на launch. Адаптер может ответить на launch позже, поэтому запрос отправляется асинхронно. TCP-адаптер (`dlv dap`) печатает адрес в stdout, клиент подключается к нему; stdio-адаптеры работают через stdin/stdout процесса.
- Ядро только записывает `core.DebugRequest` и хранит состояние для отрисовки; `internal/server/debug.go` владеет процессом адаптера и обрабатывает `stopped`, `continued`, `terminated` и `output` вне core-горутины. Стек, scopes и верхний уровень variables загружаются при остановке; дочерние значения — лениво при раскрытии. `stackTrace`/`scopes`/`variables`/`evaluate` никогда не выполняются в цикле ядра.
- `F5` запускает или продолжает, `Shift-F5` останавливает, `F9`/`:break` ставит брейкпоинт, `F10`/`F11`/`Shift-F11` шагают, `Space b` открывает или скрывает панель Debug. Панель показывает кадры стека и переменные текущего кадра; `j`/`k` ходят, `Enter` выбирает кадр или раскрывает значение, `h` сворачивает. Брейкпоинты видны красной точкой в gutter, строка остановки — `▶`. `:debug output` открывает вывод программы, `:debug eval <expr>` вычисляет выражение.
- `debug.*` доступен через Core API и MCP (`debug_status`, `debug_breakpoints`, `debug_start`, `debug_stop`, `debug_continue`, `debug_step`, `debug_stack`, `debug_variables`, `debug_evaluate`); событие `debug.changed` рассылается подписчикам при старте, остановке, продолжении и завершении. `EZH_DAP_REAL=1 go test ./internal/dap -run TestRealDelve` проверяет настоящий `dlv dap`, если он установлен.

## 9. Git

**Реализовано в M5.** Корень worktree определяется при старте сессии по её рабочей папке; чтение идёт через `git` CLI в машиночитаемых форматах: `status --porcelain=v2 -z`, `diff --unified=3`, `blame --porcelain`, `log -z` и `show`. go-git не понадобился: CLI уже даёт хуки, credential helpers, подпись и привычное поведение, а объём истории в редакторе невелик. Запись (stage, revert, commit, switch, stash, worktree) тоже идёт через CLI и сериализуется в `internal/git.Repo`.

- Core никогда не запускает git. Он только записывает `GitRequest`; серверный воркер `internal/server/git.go` выполняет команду и возвращает статус, ханки и blame через `SetGitStatus`/`SetGitDiff`/`SetGitBlame`. Поэтому курсор и отрисовка не ждут CLI, даже если агент одновременно ставит ханк или делает коммит.
- Gutter показывает изменения рабочего дерева относительно HEAD: `+` добавлено, `~` изменено, `-` удалено (чистое удаление помечается на строке после вырезанного места). `]c`/`[c` ходят по изменённым строкам, `Space g s`/`Space g r` ставят или откатывают ханк из diff рабочего дерева против индекса.
- Inline blame текущей строки (`автор, 2d ago · summary`) приходит отдельным запросом и обновляется при движении курсора; `Space g b` выключает его.
- Окно **Commit** (Space g c) показывает файлы с галочками, сообщение и amend (`Ctrl-a`). `Ctrl-s` ставит выбранные файлы и коммитит их; незакоммиченные ханки можно предварительно поставить через gutter. Ошибки git остаются в окне.
- **Log** (Space g l) — список коммитов с refs; `Enter` открывает полный патч выбранного коммита, `Esc` возвращает к списку. `:git diff [--staged]` показывает diff активного файла.
- Ветки (`:git branch [name]`, `:git checkout <branch>`), stash (`:git stash`, `:git stash pop`) и worktree (`:git worktree add <path> [branch]`) работают из командной строки; список веток открывается палитрой.
- **Core API и MCP:** `git.status`, `git.diff`, `git.stage` (файл или ханк) и `git.commit`; в MCP — `git_status`, `git_diff`, `git_stage`, `git_commit`. Статус в TUI обновляется после действий агента.
- **3-way merge** конфликтов: `Space g m` или `:git merge` разбирает маркеры `<<<<<<<`/`|||||||`/`=======`/`>>>>>>>` и открывает три панели ours | result | theirs. `o` берёт нашу сторону, `t` — чужую, `b` — обе, `u` возвращает конфликт в неразрешённое состояние, `n`/`p` ходят по конфликтам. `Ctrl-s` применяет результат одной правкой буфера, сохраняет файл и ставит его через `git add`; закрытие без `Ctrl-s` не трогает буфер. В окне статуса `Enter` на конфликтном файле сразу открывает merge-вид. Разбор и представления живут в `internal/merge`, ядро только хранит выборы и рисует панели.
- **Внешний merge-tool (M10):** `ezh mergetool` принимает как один путь к `$MERGED`, так и порядок аргументов git (`$LOCAL $BASE $REMOTE $MERGED`). Команда подключается к сессии проекта (или запускает её), через Core API `ui.merge` открывает в ней merge-вид и отдаёт терминал обычному TUI. Фоновый наблюдатель за файлом закрывает TUI, как только в сохранённом файле не осталось маркеров, после чего `ezh mergetool` ставит файл в индекс и выходит с кодом 0; если пользователь отсоединился с неразрешёнными конфликтами — код 1. Поэтому в `git config` имеет смысл `mergetool.ezh.trustExitCode = true`:

```ini
[merge]
    tool = ezh
[mergetool "ezh"]
    cmd = ezh mergetool "$LOCAL" "$BASE" "$REMOTE" "$MERGED"
    trustExitCode = true
```

Наблюдатель использует fsnotify на папку файла, а не опрос `git status`, поэтому не мешает параллельным git-операциям и видит атомарные переименования. Сессия после выхода из merge-tool продолжает работать, как и после обычного detach: в ней остаются буферы, агенты и LSP.

## 10. Плагины

### 10.1 Установка из git

```
ezh plugin add github.com/user/ezh-harpoon          # последний тег
ezh plugin add gitlab.com/x/y@v1.2.0                  # тег
ezh plugin add https://git.example.com/z.git@a1b2c3d  # коммит
ezh plugin add --yes ./my-plugin                      # локальный путь
ezh plugin list
ezh plugin update [name]   # показывает git log и diff --stat перед обновлением
ezh plugin rm name         # удаляет plugins/<name> и data/<name>
ezh plugin sync            # приводит установку к [plugins] install
```

- Клон в `~/.ezh/plugins/<name>/` (с `.git`, чтобы `update` не качал заново). Без ref берётся последний тег (`git tag --sort=-v:refname`), иначе `HEAD`.
- Lock-файл `~/.ezh/config/plugins.lock` хранит имя, исходный URL, запрошенный ref, точный SHA и версию. Без ref `ref` пуст: `update` снова берёт последний тег; с ref обновление остаётся на этой ветке/теге. Lock пишется атомарно и годится для dotfiles.
- Манифест читается после клонирования; имя из манифеста задаёт папку. Совпадение папки и манифеста проверяется при каждом запуске, битые плагины не мешают остальным.
- При установке печатаются запрошенные capabilities и спрашивается подтверждение; `--yes` пропускает вопрос. Обновление, которое только сужает права, не спрашивает; новые capabilities требуют подтверждения.
- `[plugins] install = ["github.com/user/repo@v1.2.0", ...]` в `config.toml` — декларативный список. `ezh plugin sync` ставит недостающие, переключает ref у существующих и удаляет записи lock, которых больше нет в списке. Данные удалённых плагинов тоже стираются.

### 10.2 Манифест `plugin.toml`

```toml
name = "harpoon"
version = "0.3.0"
api = "1"                       # версия Plugin API
kind = "lua"                    # lua | process
entry = "init.lua"
capabilities = ["buffer.read", "ui.panel", "keymap"]   # что плагину разрешено
```

`entry` — относительный путь внутри папки плагина; выход за неё (`..`, абсолютный путь) запрещён. Для `kind = "process"` entry должен быть исполняемым файлом. Неизвестные поля манифеста и неизвестные capabilities — ошибка, чтобы опечатка не отключала права молча. Известные capabilities: `buffer.read`, `buffer.edit`, `buffer.save`, `ui.notify`, `ui.panel`, `command`, `keymap`, `data`, `events`, `task`.

### 10.3 Два вида плагинов

| Вид | Для чего | Как работает |
|---|---|---|
| **Lua** (gopher-lua, чистый Go, ~1 МБ к бинарю) | Кеймапы, команды, панели, мелкая логика — 90% плагинов | Выполняется в процессе сервера в отдельной горутине, вызывает API через таблицу `ezh.*`, ограничен своими capabilities |
| **Process** | Тяжёлые вещи на любом языке: индексаторы, интеграции, свои агенты | Отдельный процесс, говорит JSON-RPC 2.0 с тем же Core API и через тот же Unix-сокет, что агенты и TUI |

Lua-плагин получает только base/table/string/math; `io`, `os`, `package`, `dofile` и `loadfile` не открываются, поэтому читать чужие файлы он может только через API. Состояние Lua трогает ровно одна горутина: команды, события и `init.lua` выполняются в ней последовательно. Обратный вызов плагина не держит core-горутину: `:command` сначала попадает в `core.PluginRequest`, сервер передаёт его в очередь плагина, а API-вызовы возвращаются в ядро через `Session.run`/`Session.call`.

Lua API:

```
ezh.command(name, fn [, detail])      зарегистрировать :name (capability command)
ezh.map("n"|"i"|"v"|"V", key, command) один ключ → команда (keymap)
ezh.on("buffer.changed"|"buffer.saved", fn)        (events)
ezh.buffer([path])                    { path, name, text, dirty, version } (buffer.read)
ezh.buffers()                         все открытые буферы
ezh.edit(version, start, end, text [, path])       (buffer.edit)
ezh.save([path])                      (buffer.save)
ezh.open(path), ezh.reveal(path, line, col)        (buffer.read)
ezh.panel(title, text)                scratch-вкладка (ui.panel)
ezh.notify(text)                      строка сообщений (ui.notify)
ezh.task(name)                        запустить задачу проекта (task)
ezh.read_data(name), ezh.write_data(name, text), ezh.data_path()  (data)
```

Process-плагин запускается сервером с рабочим каталогом `plugins/<name>/` и переменными `EZH_HOME`, `EZH_SESSION`, `EZH_SOCKET`, `EZH_CLIENT=plugin`, `EZH_PLUGIN`, `EZH_PLUGIN_DATA`. Он сам подключается к сокету и после `initialize` пользуется Core API как агент. stdout/stderr пишутся в `state/plugins/<name>.log`; завершение процесса показывается в строке сообщений. `:plugins` перечисляет загруженные команды.

Capabilities проверяет Lua-хост: каждая функция `ezh.*` сверяется с манифестом. Process-плагин — доверенный отдельный процесс, а не песочница: он получает сокет сессии и может вызывать Core API напрямую, поэтому capability-список для него носит декларативный характер. Устанавливайте process-плагины только из источников, которым доверяете.

WASM (wazero, чистый Go без cgo) можно добавить позже как третий вид, если понадобится песочница для плагинов на любом языке. На старте он не нужен: это лишний вес и ещё один API, который придётся поддерживать.

### 10.4 Что может плагин

Зарегистрированные команды попадают в Find Action и Search Everywhere; кеймапы работают в normal, insert, visual и visual-line режимах. Плагин подписывается на `buffer.changed`/`buffer.saved`, открывает scratch-панели, читает и версионированно правит буферы, сохраняет их, запускает задачи проекта и хранит состояние в `data/<name>/`.

Пока не реализованы как plugin API: источники для Search Everywhere, добавление языков/LSP-конфигов, загрузка грамматик и расширение MCP-набора. Это следующие расширения того же хоста, а не отдельный механизм.

## 11. Конфигурация и файлы: всё в одном месте

**Принцип:** у редактора **одна корневая папка** `EZH_HOME` (по умолчанию `~/.ezh`). Всё, что он пишет на диск, лежит внутри неё. Полное удаление — `rm -rf ~/.ezh` и сам бинарь, без хвостов в `~/.config`, `~/.local`, `~/Library` и `/tmp`.

```
~/.ezh/                    # = $EZH_HOME
  config/                    # ← только это кладётся в dotfiles / git
    config.toml              #   всё в одном файле: [editor] [keymap] [languages] [debuggers] [agents] [plugins]
    init.lua                 #   необязательный пользовательский скрипт
    plugins.lock             #   точные SHA плагинов
  plugins/<name>/            # клоны плагинов
  data/<plugin>/             # единственное место, куда плагин может писать
  grammars/                  # скомпилированные грамматики tree-sitter
  lsp/                       # установленные через ezh языковые серверы
  state/                     # undo-история, сессии, раскладки, журналы агентов
  cache/                     # всё, что можно удалить без потерь (ezh clean)
  run/                       # сокеты сессий и pid-файлы
  logs/
```

Реализованы секции `[editor]`, `[agents]`, `[languages]`, `[debuggers]`, `[plugins]` и `[remote]` (неизвестные ключи — ошибка, чтобы опечатки не терялись). Настройки редактора:

```toml
[editor]
keys = "vim"         # или "select"
tab_width = 4
mouse = true
line_numbers = true
scroll_off = 3
```

Плагины можно держать декларативно; `ezh plugin sync` приводит установку к этому списку:

```toml
[plugins]
install = ["github.com/user/ezh-harpoon@v1.2.0", "gitlab.com/x/y"]
```

Удалённые сессии используют локальный `ssh`; нестандартные порт и ключ задаются в `[remote]`:

```toml
[remote]
ssh = "ssh"
args = ["-p", "2222", "-i", "~/.ssh/work"]
ezh = "ezh"          # путь к ezh на удалённом хосте
```

`ezh ssh host /path/to/project` запускает `ezh start` на удалённой машине, если сессии ещё нет, и подключает локальный TUI к её сокету через `ezh bridge`. `Ctrl-q d` закрывает только SSH-соединение; сессия, агенты и несохранённые буферы остаются на удалённом хосте. `remote.ezh` можно указать абсолютным путём, если удалённый shell не видит `ezh` в `PATH`.

`ezh grammar fetch <lang>` поддерживает `go`, `rust`, `python`, `javascript`, `typescript`, `tsx`, `json`, `c`, `cpp` и `lua`. Для команды нужны `git` и C-компилятор `cc`: исходники клонируются в `cache/grammars/<lang>`, временные файлы компилятора направляются в `cache/tmp`, а `<lang>.dylib` (macOS) или `<lang>.so` (Linux) и `<lang>.scm` атомарно устанавливаются в `grammars/`. Грамматика загружается при создании `syntax.Document`; при её отсутствии или ошибке загрузки используется regex fallback. Динамическая загрузка доступна в CGO-сборке, а `-tags notreesitter` или `CGO_ENABLED=0` оставляет только чистый Go backend.

Языковые серверы настраиваются в `[languages.<name>]`. Переопределять можно любое поле; недостающие берутся из встроенного дефолта:

```toml
[languages.go]
command = ["gopls"]

[languages.zig]
extensions = [".zig"]
root_markers = ["build.zig"]
command = ["zls"]
language_id = "zig"
```

`ezh lsp install gopls|rust-analyzer|pyright|typescript-language-server|vscode-json-language-server` кладёт сервер в `lsp/bin` и использует только `$EZH_HOME`: `GOBIN`, `GOPATH`, `GOMODCACHE`, npm-префикс и `TMPDIR` направлены внутрь дома. `clangd` и `lua-language-server` берутся из `PATH` или задаются явной командой. `ezh lsp status` показывает итоговые команды для каждого языка.

Отладчики настраиваются в `[debuggers.<name>]`; Go работает без настройки через `dlv dap`:

```toml
[debuggers.python]
extensions = [".py"]
command = ["python3", "-m", "debugpy.adapter"]
transport = "stdio"
launch = { program = "${file}" }
```

`transport` — `stdio` или `tcp`, `request` — `launch` или `attach`. В `launch`/`attach` раскрываются `${file}`, `${fileDir}` и `${workspace}`; относительные пути считаются от папки сессии.

Аварийное завершение: терминал восстанавливается, несохранённый текст пишется в `state/recover/`, журнал — в `logs/crash-*.log`. Сохранение файла — через временный файл рядом с ним и `rename` (права сохраняются, симлинк остаётся симлинком); это единственная запись вне `EZH_HOME`, и она касается только редактируемого файла.

Правила:
- **Один файл конфига.** Всё в `config.toml`. Если он разрастается, можно вынести секции через `include = ["keymap.toml"]`, но только внутри `config/`.
- **Переносной режим.** `EZH_HOME=/path/to/dir` — и вся установка (конфиг, плагины, грамматики, LSP) живёт там. Удобно для флешки, отдельного профиля или тестов. Если рядом с бинарём лежит папка `ezh-home/`, она подхватывается автоматически.
- **Ничего глобального.** `ezh lsp install` ставит серверы в `~/.ezh/lsp/` (свой `GOBIN`, `npm --prefix`, распакованные релизы), а не через `go install`, `npm -g` или brew. Грамматики компилируются в `~/.ezh/grammars/`.
- **Плагины изолированы.** Lua-плагин видит только свою папку `plugins/<name>/` (только чтение) и `data/<name>/` (запись); доступ к файлам проекта у него есть только через API буферов. Process-плагин запускается с этими путями в окружении, но как обычный процесс не песочница. Удаление плагина стирает обе его папки.
- **Чужие конфиги не трогаем.** Например, MCP-конфиг Claude Code сам не правим: `ezh mcp config` печатает готовый сниппет, а вставляет его пользователь.
- **Проектные настройки по желанию.** В проекте может быть **один файл** `.ezh.toml` (задачи и политики агентов для этого проекта). Он никогда не создаётся автоматически, а раскладка и состояние проекта хранятся в `~/.ezh/state/`, а не в репозитории. Языковые серверы настраиваются в `config.toml`.
- **Исключение — lock-файл Claude Code.** Для IDE-протокола (раздел 4.1, п. 0) ezh пишет `<port>.lock` в `$CLAUDE_CONFIG_DIR/ide/` или `~/.claude/ide/` — этого требует сам Claude Code. Каталог имеет права `0700`, файл `0600`; запись атомарная. Файл живёт, пока работает сессия, и удаляется при выходе только если токен всё ещё совпадает. Отключается в `[agents] claude_ide = false`.
- **Исключение — сокеты.** Путь Unix-сокета ограничен ~104 байтами. Если `~/.ezh/run/...` длиннее (бывает с переносным режимом), сокет создаётся в `$TMPDIR/ezh-<uid>/`, а в `run/` кладётся указатель на него.
- **Прозрачность.** `ezh where` печатает все используемые пути, `ezh doctor` проверяет, что за пределами `EZH_HOME` ничего не лежит.

## 12. CLI

```
ezh [path]                 # attach к сессии проекта или создать новую
ezh attach [session]
ezh start [--session s] [--keys vim|select] [path]
                             # запустить headless-сессию без TUI
ezh bridge [--session s]   # stdio ↔ сокет сессии (удалённая сторона ssh)
ezh ssh [--session s] [--keys k] [--ssh-arg arg] <host> [path]
                             # подключиться к сессии на другом хосте
ezh mergetool [--session s] [--keys k] <merged> | <local> <base> <remote> <merged>
                             # 3-way merge для git mergetool
ezh ls                     # сессии, клиенты, агенты, статусы
ezh kill <session>
ezh serve --headless [path]
ezh mcp --session <s>      # stdio MCP-мост для агентов
ezh mcp --agent <name>     # идентичность соединения для политики и журнала
ezh agent run [--session s] [--no-attach] [--worktree <branch>] -- <command> [args...]
ezh agent acp [--session s] [--no-attach] [--worktree <branch>] -- <command> [args...]
ezh agent list|show|close [--session s] [id]
ezh plugin add|rm|update|sync|list
ezh grammar fetch <lang>
ezh lsp status
ezh lsp install <name>
ezh where                  # все пути, которые использует редактор
ezh doctor                 # проверка окружения и посторонних файлов
ezh clean                  # очистить cache/
ezh mcp config             # напечатать MCP-сниппет для агента
```

## 13. Внутреннее устройство сервера

- **Цикл ядра:** состояние редактора (буферы, окна, курсоры) принадлежит одной горутине `core`, поэтому мьютексов на горячем пути нет. Все изменения приходят в неё сообщениями через канал: ввод клиентов, правки агентов, события подсистем.
- **Транспорт и протокол:** JSON-RPC 2.0 поверх Unix-сокета, по одному объекту на строку (`internal/rpc`). Рукопожатие `initialize` сверяет версию протокола; TUI-клиент шлёт `ui.attach`/`ui.resize` и нотификации `input.*`, сервер отвечает нотификацией `ui.frame` — полным кадром или диффом ячеек вместе с курсором и заголовком (`internal/proto`). Агенты пользуются теми же `buffer.list/read/edit/save`, `ui.reveal`, `ui.merge`, `session.*`, `editor.selection` и `events.subscribe`; события `buffer.changed`, `buffer.saved` и `selection.changed` получают только подписчики. Правки `buffer.edit` версионированы: устаревшая версия отклоняется вместе со свежим текстом.
- **Сессии:** имя сессии — имя папки проекта (санитизированное). Сокет лежит в `run/<name>.sock` (при длинном пути — в `$TMPDIR` с указателем в `run/`), pid — в `run/<name>.pid`. Если сессии ещё нет, `ezh [file]` запускает `ezh serve --headless` отдельным процессом в собственной сессии, поэтому закрытие терминала её не убивает; `ezh ls`, `attach` и `kill` ходят через Core API.
- **Detach:** `Ctrl-q d` или `:detach` отключают только текущий TUI-клиент; сервер продолжает работать. `:q` останавливает сессию (с обычной проверкой несохранённых правок).
- **Удалённые сессии:** `ezh start --porcelain` поднимает обычный headless-сервер и печатает имя сессии одной строкой `ezh-session: <name>`. `ezh bridge` соединяет stdin/stdout со сокетом этой сессии, а `ezh ssh host path` запускает `ssh -T host 'ezh bridge ...'` и отдаёт получившийся поток обычному клиенту. Сессия остаётся на удалённом хосте, поэтому detach закрывает только SSH; пути и имена экранируются для удалённого shell, а `[remote] ssh/args/ezh` задают локальную команду ssh и удалённый бинарь.
- **Агенты и ревью:** `AgentHub` запускает PTY вне core-горутины, а в ядро отправляет только копии `term.Frame`. Claude bridge — отдельный Core API клиент. `internal/acp` запускает ACP-агента и держит его транскрипт в `server/acp.go`; ядро получает только готовые строки чата. Политики проверяются middleware на каждом MCP/ACP-соединении, а `ask` и `ui.ask` ждут в очередях сервера. `propose`-правки складываются в `core.changeset` с baseline на файл; `:agent review` применяет accept/revert к буферу. Операции над одним ревью сериализованы: принятие, отклонение, закрытие вкладки и disconnect не могут завершить `openDiff` дважды; disconnect закрывает только diff этого WebSocket-клиента.
- **Подсистемы** (LSP, DAP, git, term, task, plugin, agent, ACP) работают в своих горутинах и общаются с ядром через каналы. Для фоновых операций используются **неизменяемые снимки** буфера.
- **Плагины:** `internal/plugin` ставит плагины из git и ведёт `config/plugins.lock`. Lua-состояние живёт в отдельной горутине; `:plugin` из ядра приходит как `core.PluginRequest`, сервер передаёт его в очередь хоста, а API-вызовы плагина возвращаются в ядро через `Session.run/call`, поэтому callback никогда не блокирует core-loop. `buffer.changed`/`buffer.saved` рассылаются подписчикам по версиям буферов. Process-плагины стартуют с `EZH_SOCKET` и подключаются как обычные Core API клиенты; их stdout/stderr идут в `state/plugins/<name>.log`.
- **LSP:** менеджер держит один процесс на язык × корень. Ядро после каждого изменения версии буфера отправляет только изменённый текст в очередь менеджера; запросы (`completion`, `hover`, `definition`, …) выполняются в отдельной горутине и возвращаются в ядро сообщением. Диагностики приходят нотификацией сервера, кэшируются и рассылаются подписчикам `diagnostics.changed`.
- **Подсветка:** `syntax.Document` выбирает tree-sitter при наличии рабочей динамической грамматики и regex backend иначе. В M3 разбор полный и синхронный: он выполняется в core-горутине при смене версии буфера, а не в фоне, но и не в цикле отрисовки. Spans кешируются по строкам; `Document.Line` только читает готовый кеш и не выделяет память на повторном чтении. Фоновый или инкрементальный разбор — отдельная будущая оптимизация, а не текущее поведение.
- **Отмена:** у каждого запроса есть `context.Context`. Новый ввод отменяет устаревшие запросы completion и hover, а отключение агента отменяет всё, что он запустил.
- **Сборщик мусора:** в цикле отрисовки буферы ячеек переиспользуются (без аллокаций на кадр); `GOMEMLIMIT` задаётся из конфига; цель — паузы не больше 1 мс.
- Рендер: на каждого клиента своё виртуальное дерево виджетов → буфер ячеек → дифф → отправка клиенту. Не чаще 120 fps, батчинг при шквале правок от агентов.
- Сохранение сессии: раскладка, открытые буферы и undo-история периодически сбрасываются на диск, поэтому сессия восстанавливается даже после перезагрузки машины.
- Протокол клиент↔сервер версионируется, чтобы старый клиент не ломал новый сервер.

## 14. Roadmap

Приоритет — как можно раньше разрабатывать ezh в самом ezh вместе с любым агентским CLI, который выбрал пользователь (бутстрап). Поэтому MCP и агентские PTY идут сразу после клиент–сервера, раньше LSP и git. Специальные bridge-протоколы остаются необязательной совместимостью.

| Этап | Содержание | Критерий готовности |
|---|---|---|
| **M0** Ядро | ✅ буфер (piece table); ✅ ядро на выделениях + раскладки vim/select; ✅ открытие и атомарное сохранение, regex-подсветка, мышь, `[editor]` в config.toml; ✅ **перечитывание файлов, изменённых снаружи** (fsnotify на папку, переживает rename; чистый буфер перечитывается одним undo-шагом с автором «диск», при несохранённых правках — конфликт: `:e!` взять с диска, `:w!` оставить своё; дифф — вместе с diff review в M2) | Комфортно править один файл, даже когда агент параллельно правит его на диске |
| **M1** Клиент–сервер | ✅ Unix-сокет и JSON-RPC 2.0 с версией протокола; ✅ attach/detach (`Ctrl-q d`, `:detach`), несколько клиентов; ✅ `ezh ls`, `attach`, `kill`, `serve --headless`, `doctor`, `clean`; ✅ базовый Core API (`buffer.list/read/edit/save`, `ui.reveal`, `events.subscribe`, события `buffer.changed`/`buffer.saved`); ✅ файл на диске сторожит сервер | Закрыл терминал, открыл — всё на месте |
| **M2** Агенты | ✅ stdio `ezh mcp` для MCP-совместимых агентов; ✅ серверные PTY-панели для любой команды, с необязательным `agents.default` и приоритетом явно указанной команды; ✅ opt-in Claude IDE WebSocket с авторизацией, lock-файлом, выделением, dirty/save и блокирующим `openDiff` с `y`/`n` и отдельной agent undo-группой. Unix/WebSocket/PTY покрыты интеграционными и race-тестами | **Бутстрап:** ezh разрабатывается в ezh вместе с агентом, которого выбрал пользователь |
| **M3** IDE-оболочка | ✅ дерево проекта, вкладки и вертикальные сплиты с мышью; ✅ Search Everywhere, Find Action, контекстное меню и настройка номеров строк; ✅ tree-sitter highlighting с динамическими грамматиками, `grammar fetch` и regex fallback; ✅ тайлинг нескольких PTY-агентов с четырёх сторон редактора, изменением размеров, разворотом панели на весь экран и независимым переключением фокуса | Навигация по проекту и работа с агентом без переключения всего экрана |
| **M4** LSP | ✅ клиент LSP поверх stdio с `Content-Length`; ✅ `[languages]` с дефолтами и переопределением, ленивый процесс на язык × корень, инкрементальная синхронизация; ✅ diagnostics в gutter/статусе/`:problems` и события `diagnostics.changed`; ✅ completion, hover, definition, references, rename, code actions и formatting в редакторе; ✅ `lsp.*` в Core API и MCP, `ezh lsp install` и `ezh lsp status`; ✅ интеграционные тесты с фейковым сервером и опциональный тест с настоящим gopls | Комфортная работа на Go/TS/Rust |
| **M5** Git | ✅ gutter `+ ~ -`, `]c`/`[c`, stage/revert ханка, inline blame, окно Commit с amend, log с патчем коммита, ветки, stash, worktree, `git.*` в Core API и MCP; ✅ 3-way merge конфликтов (ours | result | theirs) с разрешением и авто-stage | Ежедневная работа с git без выхода |
| **M6** Агенты II | ✅ политики прав в `config.toml` и `.ezh.toml`; ✅ changeset-ревью для любых MCP-агентов (`:agent review`); ✅ ACP-клиент с чат-окном и окном разрешений; ✅ worktree-изоляция (`ezh agent run/acp --worktree`); ✅ уведомления, очередь вопросов (`ui.ask`), ✅ TaskRunner и структурированный журнал действий; ✅ несколько агентов параллельно в разных worktree | Несколько агентов параллельно в разных worktree |
| **M7** Плагины | ✅ установка из git с lock и подтверждением прав; ✅ `list/rm/update/sync` и `[plugins] install`; ✅ Lua API (`command`, `map`, `on`, буферы, панели, данные, задачи, события); ✅ process-плагины через тот же Core API и Unix-сокет | Сторонний плагин ставится одной командой |
| **M8** Отладчик | ✅ DAP-клиент (stdio/TCP, launch/attach, брейкпоинты, стек, scopes, variables, evaluate); ✅ Go через `dlv dap` и настройка любых адаптеров в `[debuggers]`; ✅ панель Debug, gutter-брейкпоинты и строка остановки, F5/F9/F10/F11; ✅ `debug.*` в Core API и MCP, событие `debug.changed`; ✅ тесты с фейковым адаптером и опциональный тест с настоящим Delve | Ставить брейкпоинт, запускать и шагать программу, не выходя из редактора |
| **M9** Удалённый доступ | ✅ `ezh start`, `ezh bridge` и `ezh ssh` поверх stdio SSH; ✅ `[remote] ssh/args` для порта и ключа; ✅ detach оставляет сессию, агентов и буферы на удалённом хосте; ✅ тесты на экранирование путей, запуск сессии, мост и транспорт | Работать с проектом на сервере из локального терминала |
| **M10** Merge-tool | ✅ `ezh mergetool` в порядке аргументов git (`$LOCAL $BASE $REMOTE $MERGED`) или с одним `$MERGED`; ✅ сессия открывает merge-вид через `ui.merge`; ✅ TUI сам закрывается, когда маркеры исчезли, файл ставится в индекс, код 0; ✅ неразрешённый файл даёт код 1 и `trustExitCode`; ✅ тесты на аргументы, разрешение, staging и ошибку | Разрешать конфликты через `git mergetool` в ezh |
| позже | WASM-плагины | |

## 15. Открытые вопросы

Пока нет — все вопросы закрыты. Новые добавлять сюда.

### Принятые решения
- **Имя:** `ezh`.
- **Лицензия:** Apache-2.0.
- **Язык:** Go (раздел 2).
- **Клавиши:** две раскладки, `vim` (по умолчанию) и `select` (Helix-подобная), на общем ядре выделений (раздел 5).
- **Плагины:** Lua 5.1 (gopher-lua) + process-плагины по JSON-RPC; WASM — только если появится реальная потребность (раздел 10).
- **ОС:** macOS и Linux; Windows — через WSL.
- **Файлы:** всё в одной папке `EZH_HOME` (раздел 11).
