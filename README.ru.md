# svodka

Telegram-юзербот для ежедневной сводки: читает историю выбранных вами чатов за
заданное окно времени, делает саммари через Claude и публикует дайджест обратно в
Telegram. Запускается как задача по расписанию в GitHub Actions — без серверов и БД.

> 🇬🇧 In English: [README.md](README.md)

## Как это работает (вкратце)

svodka заходит в Telegram **под вами** (юзербот на MTProto, а не бот), потому что
обычный бот не видит историю произвольных чатов. Вы логинитесь один раз,
интерактивно; на выходе — base64-*сессия*, которая кладётся в GitHub-секрет и
переиспользуется каждым запуском по расписанию. За один прогон svodka читает заданные
чаты за последние `window_hours`, делает саммари через Claude (map-reduce при большом
объёме) и публикует дайджест в `target_chat`.

## Развёртывание

### Требования
- Аккаунт Telegram.
- `api_id` и `api_hash` с <https://my.telegram.org> → **API development tools**.
- Ключ Anthropic API с <https://console.anthropic.com>.

### Почему приватный репозиторий
Публичный репозиторий открывает логи Actions и аккаунт, под которым они выполняются.
Создавайте проект из этого template как **приватный** репозиторий.

### Шаги

1. [![Use this template](https://img.shields.io/badge/Use_this_template-2ea44f?style=for-the-badge&logo=github&logoColor=white)](https://github.com/new?template_name=svodka&template_owner=loadkpi) — выберите видимость **Private**, нажмите **Create repository**.
2. Получите `api_id` / `api_hash` на <https://my.telegram.org>.
3. **Залогиньтесь в Telegram** (один раз). Откройте Codespace — это браузерный
   терминал, локальный тулчейн не нужен — сделайте `api_id`/`api_hash` доступными с
   префиксом `SVODKA_` и запустите команду логина. Codespace может несколько минут
   собираться («Building codespace…») прежде чем откроется терминал — это нормально,
   просто подождите.
   ```sh
   export SVODKA_TELEGRAM_API_ID=<api_id>
   export SVODKA_TELEGRAM_API_HASH=<api_hash>
   go run ./api/cmd/login
   ```
   Введите номер телефона, код из Telegram и пароль 2FA, если он у вас есть. При успехе
   сессия сохраняется:
   - Если рядом есть `gh` CLI с правом писать секреты, логин сам положит её в секрет
     `SVODKA_TELEGRAM_SESSION`.
   - Иначе логин напечатает строку сессии с предупреждением. Вставьте её в
     **Settings → Secrets and variables → Actions** как `SVODKA_TELEGRAM_SESSION`
     вручную и очистите терминал.

   Логин всегда выполняет новый вход и игнорирует уже заданный `SVODKA_TELEGRAM_SESSION`.

   Команда логина никогда не логирует телефон, код или пароль и печатает сессию только
   в запасном (ручном) сценарии.
4. **Добавьте ключ Anthropic** как секрет Actions `SVODKA_ANTHROPIC_KEY`
   (Settings → Secrets and variables → Actions). Если хотите ещё и тест-прогон из
   Codespace — экспортируйте его и там.
5. **Отредактируйте `config.yml`** (можно прямо в web-UI): перечислите `source_chats`
   и пока оставьте `target_chat: "me"`. См. раздел «Настройка» ниже.
6. **Проверьте настройку до первого запуска.** Вкладка **Actions** (включите
   workflows, если попросят) → **Doctor** → **Run workflow**. Зелёный прогон значит, что
   конфиг, сессия Telegram, все чаты и ключ LLM в порядке; ничего не отправляется. См.
   [Проверка перед первым запуском](#проверка-перед-первым-запуском).
7. **Тестовый прогон.** Откройте вкладку **Actions**,
   выберите **Daily digest** → **Run workflow**. При `target_chat: "me"` дайджест
   придёт в ваши **Saved Messages**. Убедитесь, что логи прогона чистые (только
   метрики — без содержимого сообщений и секретов).
8. **Боевой режим.** Поменяйте `target_chat` на группу/канал, куда можете писать. При
   желании поправьте расписание — см. раздел «Расписание».

### Проверка перед первым запуском

`doctor` проверяет настройку, ничего не отправляя. Запускайте из вкладки **Actions**
(**Doctor** → **Run workflow**) — секрет нельзя прочитать обратно, поэтому сессия обычно
есть только там — или локально с теми же переменными `SVODKA_`, что и у задачи:

```sh
make doctor                                          # берёт config.yml
go run ./api/cmd/doctor --config config.local.yml    # или другой файл
```

Не запускайте его локально, пока идёт прогон по расписанию: сессия Telegram,
используемая из двух мест одновременно, аннулируется (`AUTH_KEY_DUPLICATED`). В Actions
эти два workflow идут по очереди, но ждать может только один запуск: если запустить Doctor
ещё раз, пока ждёт сводка, она будет отменена.

| Проверяется | Не проверяется |
|---|---|
| `config.yml` и обязательные секреты | — |
| сессия Telegram | — |
| каждый чат-источник находится и его история читается | — |
| каждый целевой чат находится | есть ли у вас право **писать** в него |
| ключ LLM; с `anthropic` — ещё и модель | с `openrouter`: имя модели и баланс аккаунта (только собственный кредитный лимит ключа) |

Чаты называются по позиции, а не по имени, и счёт идёт с **0**: `source_chats[1]` —
второй чат списка, `routes[0].target_chat` — получатель первого маршрута. Проваленная
проверка делает прогон красным, например:

```
[ok] config
[ok] telegram: signed in
[ok] source_chats[0]
[FAIL] source_chats[1]: cannot open the chat (USERNAME_NOT_OCCUPIED)
       fix: check the spelling and that the signed-in account can open this chat; a numeric id works only for chats in your dialog list; invite links are not supported; if all that is right, run doctor again
[ok] target_chat (posting rights not checked)
[ok] llm: anthropic key and model accepted

failed checks: 1
```

## Настройка

Не-секретные настройки живут в `config.yml` (правится в web-UI). Секреты сюда не
кладутся. Документированный пример — [`config.example.yml`](config.example.yml).

| Настройка | По умолчанию | Значение |
|---|---|---|
| `source_chats` | — (обязательно) | Чаты для чтения: `@username`, ссылка `t.me/<name>` или числовой id для приватных чатов без юзернейма. |
| `target_chat` | `"me"` | Куда публиковать. `"me"` = ваши Saved Messages (безопасный предпросмотр); `"@group"` = группа/канал (боевой режим). |
| `window_hours` | `24` | На сколько часов назад читать. `0` в файле означает значение по умолчанию, `--window-hours 0` — ошибка. |
| `output_lang` | `"ru"` | Язык дайджеста (ISO 639-1, напр. `ru`, `en`). |
| `timezone` | `"UTC"` | IANA-таймзона для времени в дайджесте (в примере — `Europe/Belgrade`). Проверяется при старте: неизвестное имя останавливает запуск до подключения к Telegram. |
| `llm_provider` | `"anthropic"` | LLM-бэкенд: `anthropic` (прямой API, дефолт) или `openrouter` (один ключ — сотни моделей через OpenAI-совместимый API OpenRouter; нужен секрет `SVODKA_OPENROUTER_KEY`). |
| `model` | `"claude-sonnet-4-6"` | При `anthropic` — id модели Anthropic (дешевле ↔ лучше): `claude-haiku-4-5` (дешевле/быстрее, ок для большинства сводок) · `claude-sonnet-4-6` (баланс) · `claude-opus-4-8` (макс. качество). При `openrouter` — **обязателен**, slug `vendor/model` из [openrouter.ai/models](https://openrouter.ai/models) (напр. `openai/gpt-5`). |
| `max_output_tokens` | `2000` | Бюджет токенов на вывод саммари. Если сводка обрезана по этому лимиту, в её конце будет пометка. |
| `extra_instructions` | `""` | Необязательная свободная инструкция к промпту дайджеста (тон, структура, акценты). Пусто = дефолт; правила формата Telegram остаются в приоритете. |
| `backlinks` | `true` | Добавлять ссылки на исходные сообщения, чтобы прыгнуть в первоисточник. Только каналы/супергруппы. Для канала с публичным @username — публичная ссылка `t.me/<username>/<msg>`, открывается всем; без юзернейма — прежняя приватная `t.me/c/<id>/<msg>`, открывается **только у участника** этого чата. `false` — отключить. |
| `routes` | — (необязательно) | Несколько дайджестов за прогон: список `{source_chats, target_chat}`. См. [Несколько дайджестов](#несколько-дайджестов-routes) ниже. |

### Выбор LLM-провайдера

`anthropic` (дефолт) ходит в Anthropic API напрямую и работает из коробки с
`SVODKA_ANTHROPIC_KEY`. Задайте `llm_provider: openrouter`, чтобы гнать ту же
суммаризацию через [OpenRouter](https://openrouter.ai): один секрет
`SVODKA_OPENROUTER_KEY` открывает сотни моделей — удобно для экспериментов с
качеством и ценой. С OpenRouter поле `model` обязательно и использует формат slug
`vendor/model` (напр. `openai/gpt-5`, `google/gemini-2.5-pro`).

### Несколько дайджестов (`routes`)

По умолчанию svodka строит **один** дайджест из `source_chats` и шлёт его в один
`target_chat`. Чтобы за один прогон отправлять разные чаты в разные target, добавьте
список `routes` — каждый маршрут это свой `source_chats` → `target_chat`:

```yaml
routes:
  - target_chat: "@team_one"
    source_chats: ["@chat_a", "@chat_b"]
  - target_chat: "@team_two"   # пусто или "" -> Saved Messages
    source_chats: ["@chat_c"]
```

Если задан `routes`, верхнеуровневые `source_chats`/`target_chat` игнорируются, а все
остальные настройки (`window_hours`, `output_lang`, `model`, `backlinks`, …) остаются
**глобальными** для всех маршрутов. Не указывайте `routes` для дефолтного поведения с
одним дайджестом. Маршруты независимы: если один упал, остальные всё равно отправятся, а
прогон помечается упавшим.

### Локальные разовые оверрайды (флаги)

Для одного локального прогона любую настройку можно переопределить флагом, не правя
`config.yml` — удобно подгонять промпт/модель и смотреть результат в «Избранном»:

```sh
go run ./api/cmd/svodka \
  --target-chat me --window-hours 2 \
  --model claude-haiku-4-5 \
  --source-chats "@chat_one,@chat_two" \
  --extra-instructions "Не более 5 пунктов."
```

Приоритет — **флаг > `config.yml` > дефолт**, применяются только реально переданные флаги
(непереданный ничего не меняет). У каждой настройки есть kebab-флаг (`--window-hours`,
`--target-chat`, `--output-lang`, `--timezone`, `--model`, `--max-output-tokens`,
`--extra-instructions`, `--backlinks`, `--source-chats`); полный список — `--help`. **Прогон по
расписанию в GitHub Actions использует `config.yml`** — флаги нужны только локально.

### Сравнение моделей (локально)

`go run ./api/cmd/eval` сравнивает качество/цену дайджеста между моделями на одинаковом
входе, полностью локально — в Telegram ничего не отправляется. `capture` переиспользует
ту же Telegram-сессию/конфиг, что и основной джоб (ключ LLM не нужен), и замораживает
текущее окно в файл-снапшот; `run` затем строит дайджест для каждой модели-кандидата по
этому снапшоту, так что все модели видят байт-идентичный вход:

```sh
go run ./api/cmd/eval capture --config config.local.yml --window-hours 24

SVODKA_OPENROUTER_KEY=... go run ./api/cmd/eval run \
  --snapshot eval/capture-20260711-120000.json \
  --models "openai/gpt-5,google/gemini-2.5-pro,anthropic/claude-sonnet-4-6"
```

Для `run` нужен `SVODKA_OPENROUTER_KEY`: все кандидаты идут через OpenRouter независимо от
вендора, включая модели Anthropic через неймспейс `anthropic/...`. Весь вывод — снапшоты,
дайджесты по моделям и сводная таблица — попадает в gitignored-папку `eval/` и никогда не
коммитится.

## Секреты

Все секреты — это секреты GitHub Actions с префиксом `SVODKA_`. Они никогда не
попадают в `config.yml`, код, логи или вывод.

| Секрет | Откуда | Примечание |
|---|---|---|
| `SVODKA_TELEGRAM_API_ID` | my.telegram.org | целое число |
| `SVODKA_TELEGRAM_API_HASH` | my.telegram.org | держать в тайне |
| `SVODKA_TELEGRAM_SESSION` | создаётся командой `login` | **полный доступ к аккаунту** — никому не передавать |
| `SVODKA_ANTHROPIC_KEY` | console.anthropic.com | ключ Anthropic API (нужен при дефолтном `llm_provider: anthropic`) |
| `SVODKA_OPENROUTER_KEY` | openrouter.ai/keys | *опционально* — только при `llm_provider: openrouter` |

> **Про имя переменной.** Конфиг-ридер добавляет префикс `SVODKA_` сам, поэтому ошибка
> о пропущенном значении может показать тег без префикса, например
> `required field APIID (env: TELEGRAM_API_ID)`. Реально задавать нужно
> **`SVODKA_TELEGRAM_API_ID`** — с префиксом.

## Расписание

Задача по умолчанию запускается ежедневно в **06:00 UTC**. Чтобы изменить — правьте
строку `cron` в [`.github/workflows/daily.yml`](.github/workflows/daily.yml); для
ручного прогона в любой момент есть **Run workflow**.

- **GitHub cron всегда в UTC.** Вычтите свой UTC-сдвиг, чтобы получить локальное время
  (напр. 08:00 Europe/Belgrade летом = 06:00 UTC).
- Запуски по расписанию — **best-effort**, возможна задержка.
- Scheduled workflow **отключается после 60 дней** без активности репозитория —
  сделайте коммит или включите его заново, чтобы возобновить.
- IP раннеров меняются между прогонами, поэтому Telegram может иногда показывать
  **«новый вход»**; уже авторизованная сессия продолжает работать.

## Если запуск упал

Упавший прогон **Daily digest** (по расписанию или ручной) виден в трёх местах:

- **Issues** — issue с заголовком `Daily digest failed`, назначенная на вас (в
  репозитории организации — без исполнителя, уведомление придёт только тем, кто следит
  за репозиторием). В ней только ссылка на запуск и
  инструкция: ни текста ошибки, ни настроек, ни названий чатов. Пока она открыта,
  повторные сбои добавляются комментариями в неё же; после закрытия следующий сбой
  заведёт новую. **Issues должны быть включены** (Settings → General → Features).
- Вкладка **Actions** — сам прогон и его лог.
- Собственное письмо GitHub об упавшем workflow, если это разрешено настройками
  уведомлений.

Сначала откройте лог прогона (**Actions → Doctor → Run workflow** тоже покажет, какая
часть настройки сломана). Мёртвая сессия Telegram выглядит как `no authorized
Telegram session`, `AUTH_KEY_UNREGISTERED`, `AUTH_KEY_DUPLICATED` или
`SESSION_REVOKED`. Чтобы обновить её, залогиньтесь заново, как в [шаге 3](#шаги):
откройте Codespace и выполните

```sh
export SVODKA_TELEGRAM_API_ID=<api_id>
export SVODKA_TELEGRAM_API_HASH=<api_hash>
go run ./api/cmd/login
```

Если login не положил секрет `SVODKA_TELEGRAM_SESSION` сам, вставьте в него
напечатанную строку. Затем **Actions → Daily digest → Run workflow** и, когда прогон
позеленеет, закройте issue. `AUTH_KEY_DUPLICATED` означает, что сессией пользовались
из двух мест одновременно: не запускайте локально, пока идёт workflow.

## Обновление из template

Репозиторий, созданный из template, **не связан** с ним, поэтому кнопки «обновить»
в один клик нет — новые версии вы подтягиваете через git-remote. Делайте это в
терминале Codespace (или в любом локальном клоне). Разовая настройка:

```sh
git remote add template https://github.com/loadkpi/svodka.git
```

Затем, когда захотите свежую версию:

```sh
git fetch template
git merge template/main --allow-unrelated-histories   # --allow-unrelated-histories нужен только в первый раз
git push
```

- **Первый merge конфликтует почти везде — это нормально.** При несвязанных историях
  git считает add/add-конфликтом каждый файл, который менялся с обеих сторон.
  Разрешайте оптом: берите сторону **template** для всего, кроме файлов, которые
  настраивали сами:
  ```sh
  git diff --name-only --diff-filter=U | while read f; do
    case "$f" in
      config.yml|.github/workflows/daily.yml) git checkout --ours -- "$f";;
      *) git checkout --theirs -- "$f";;
    esac; git add "$f"
  done
  git commit
  ```
  Последующие merge уже имеют общую историю и конфликтуют только там, где вы
  реально разошлись.
- **Сохраните свой `config.yml`.** Это файл, который вы настроили под себя, поэтому
  merge обычно конфликтует именно в нём — разрешите конфликт, оставив **свои**
  чаты/таргеты и подобрав новые ключи из обновления (`git checkout --ours config.yml`
  целиком оставит вашу версию). **Секреты не затрагиваются** — они в GitHub Secrets,
  а не в репозитории.
- **Если меняли cron в `daily.yml` — он тоже конфликтует.** Оставьте своё расписание,
  но сравните файл с template-версией: обновления могут добавлять новые строки
  секретов в `env:` шага `Run digest` (так появился `SVODKA_OPENROUTER_KEY`) — без
  них свеженастроенный провайдер не увидит свой ключ.
- **Если держите свой `daily.yml`, перенесите вручную две вещи:** job
  `report-failure` (заводит issue при упавшем прогоне) и блок `concurrency` у job
  `digest`.
- После merge прогоните приёмочный гейт (`make build && make vet && make test`) и
  запустите **Run workflow**, чтобы убедиться, что обновление работает, до следующего
  запуска по расписанию. Чтобы проверка не ушла в рабочие чаты, сначала поставьте
  `target_chat: "me"` в `config.yml` — если используете `routes`, то **в каждом
  маршруте**: верхний `target_chat` в этом случае игнорируется. Закоммитьте и запушьте
  правку до запуска (workflow читает `config.yml` из репозитория), а после проверки
  верните свои значения.
- Если истории сильно разошлись и кроме `config.yml` сохранять нечего, можно вместо
  merge перенести отдельные коммиты (`git log template/main` — посмотреть их, затем
  `git cherry-pick <sha>`).

## Безопасность и приватность
- Сессия — это полный доступ к вашему аккаунту Telegram. Держите репозиторий
  приватным и никогда не коммитьте и не передавайте строку сессии.
- Секреты живут только в GitHub Secrets — не в `config.yml` и не в коде.
- Логгер пишет только метрики и ваш числовой user id, без содержимого сообщений;
  встроенный MTProto-логгер отключён.

## Лицензия
MIT — см. [LICENSE](LICENSE).
