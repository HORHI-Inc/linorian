# LINORIAN

**Family & Lineage**

*Explore your lineage. Preserve your heritage.*

**Genealogical Knowledge Management System** — открытая платформа для исследования, организации, сохранения и совместного изучения семейной истории.

Открытый проект [HORHI](#об-авторе) · Open Source · Self-hosted · Evidence-based

Репозиторий: [github.com/HORHI-Inc/linorian](https://github.com/HORHI-Inc/linorian) — приватный до готовности первой фазы.

---

LINORIAN — это не просто конструктор генеалогических деревьев. Платформа объединяет персон, семейные связи, исторические события, документы, архивные источники, свидетельства и исследовательские материалы в единую структурированную базу знаний.

Она помогает не только узнать, кто кому приходится родственником, но и понять, откуда происходят сведения, какими документами они подтверждаются, где существуют противоречия и какие вопросы ещё предстоит исследовать.

**Ключевая идея:** семейная история должна быть не просто нарисована, а исследована, документирована, связана и сохранена для следующих поколений.

> LINORIAN is more than a family tree. It is a knowledge base for generations.

## Что внутри

| Модуль | Что делает |
|---|---|
| **Core** | Персоны и варианты имён, семейные союзы, типизированные связи, события, факты, независимые деревья |
| **Tree** | Интерактивное дерево, предки и потомки, группы семей, навигатор связей, таймлайн, сравнение деревьев |
| **Research** | Исследовательские проекты, источники и архивы, цитаты, доказательства, гипотезы, противоречия |
| **Places** | Исторические места, варианты названий, административные границы, маршруты миграции, исторические карты |
| **Archive** | Документы и сканы, фото и медиа, архивные коллекции, метаданные, связи с источниками |
| **Collaboration** | Участники и роли, общие деревья, мастер-ветви, история изменений, согласование конфликтов |
| **AI** | OCR/HTR, распознавание рукописи, извлечение фактов, анализ документов, сравнение источников, помощник исследователя |
| **Publishing** | Родословная книга, публичные деревья, PDF/SVG, GEDCOM, библиография, полный архив и backup |

Подробно — [обзор продукта](docs/product/overview.md) и [модули и навигация](docs/product/modules.md).

## Принципы

1. **Evidence-first** — значимые исторические утверждения связаны с источниками и доказательствами.
2. **Data ownership** — пользователь контролирует свои данные и может перенести их на другую инфраструктуру.
3. **Human-approved AI** — ИИ предлагает варианты, но не устанавливает историческую истину самостоятельно.
4. **Privacy by design** — права доступа применяются в интерфейсе, API, поиске, экспорте и AI-задачах.
5. **Open architecture** — внешние сервисы подключаются через адаптеры.
6. **Collaborative research** — несколько исследователей ведут дерево и согласовывают изменения.
7. **Long-term preservation** — полные резервные копии и проверенное восстановление данных.

## Состояние: второй релиз

**v2.0.0 — 10 декабря 2026.** Phase 2 «LINORIAN Research» закрыта: к дереву добавлен исследовательский контур — архивы и источники, цитаты, утверждения и доказательства, документы с контрольными суммами, места с историческими названиями и карта, сквозная приватность живых персон. Phase 1 (доступ, персоны, связи, события, поиск, граф, история, backup, экспорт) вошла в v1.0.0.

Что изменилось — в [CHANGELOG.md](CHANGELOG.md); текущее состояние работ — только на [доске](BOARD.md).

## Быстрый старт

```
copy .env.example .env             # заполнить POSTGRES_PASSWORD и SESSION_SECRET
scripts\check-env.cmd              # что установлено, чего не хватает
docker compose up -d postgres      # база с PostGIS
go run ./apps/api/cmd/migrate up   # схема БД
go run ./apps/api/cmd/api          # API на :8080
curl http://localhost:8080/healthz
scripts\gate.cmd                   # гейт: Go, compose, ссылки в документации
```

Если PowerShell 7 установлен, вместо `scripts\*.cmd` работают `pwsh -File scripts/check-env.ps1` и `pwsh -File scripts/gate.ps1`. Подробности окружения и установки — в [docs/setup.md](docs/setup.md).

## Структура репозитория

```
linorian/
├── apps/                   web, api, worker, telegram-bot, ai-worker
├── packages/               ui, genealogy, api-client, shared
├── infrastructure/         docker, compose, migrations, monitoring
├── docs/                   продукт, архитектура, API, интеграции, ADR, спеки
├── db/                     черновик физической модели
├── fixtures/               только синтетические данные
├── scripts/                гейт и проверка окружения
├── tests/                  сквозные и нагрузочные проверки
├── compose.yaml            базовый контур развёртывания
├── AGENTS.md               правила работы агентов
├── BOARD.md                состояние работ
├── SPEC.md                 стабильные решения и границы
├── PLAN.md                 этапы, риски, ресурсы
└── README.md
```

Каталог `apps/api` содержит каркас backend: HTTP-сервер, конфигурацию, `/healthz` и служебные команды миграций. Остальные каталоги `apps/` и `packages/` пока содержат только README с границами: их код появится по этапам [PLAN.md](PLAN.md). Раскладка соответствует [ADR-001](docs/adr/ADR-001-modular-monolith.md) — модульный монолит с выделением сервисов только по доказанной необходимости.

## Что где лежит

| Путь | Что внутри |
|---|---|
| [docs/product/brand.md](docs/product/brand.md) | бренд-паспорт: идентичность, иерархия HORHI → LINORIAN, правила употребления имени |
| [docs/product/overview.md](docs/product/overview.md) | обзор продукта: задача, аудитория, уровни L1–L3, границы |
| [docs/product/modules.md](docs/product/modules.md) | модули, разделы интерфейса, соответствие доменным модулям backend |
| [SPEC.md](SPEC.md) | стабильные решения владельца: что входит, чего не делаем |
| [PLAN.md](PLAN.md) | этапы, риски, ресурсы |
| [docs/requirements/](docs/requirements/) | SRS и перечень требований ТЗ, приоритеты, критерии приёмки |
| [docs/architecture/](docs/architecture/) | обзор архитектуры, функциональная и прикладная, модель данных, инфраструктура, приватность, branch sync, эволюция сервисов |
| [ТЗ v2.0](<docs/architecture/GKMS LINORIAN_ТЗ_v2.0.md>) | техническое задание GKMS LINORIAN: рабочая версия; версия для владельца — `GKMS LINORIAN_ТЗ_v2.0.docx` в корне, прошлые редакции — [архив](docs/architecture/archive/) |
| [docs/VERSIONS.md](docs/VERSIONS.md) | реестр версий документов и правила их синхронизации |
| [CHANGELOG.md](CHANGELOG.md) | история версий продукта |
| [docs/releases/](docs/releases/) | заметки о релизах |
| [docs/api/](docs/api/) | соглашения API и контракт [OpenAPI](docs/api/openapi.yaml) |
| [docs/integrations/](docs/integrations/) | Telegram, Immich, соцсети, архивы России и СНГ |
| [docs/migration/myheritage.md](docs/migration/myheritage.md) | мастерская миграции с MyHeritage |
| [docs/adr/decisions.md](docs/adr/decisions.md) | архитектурные решения ADR-001…ADR-015 |
| [docs/development/cex-process.md](docs/development/cex-process.md) | процесс «Цех» (CEX): пять шагов от вопроса до merge |
| [docs/specs/](docs/specs/) | спеки задач `EP-NNN-*.md` и шаблон |
| [docs/open-questions.md](docs/open-questions.md) | вопросы, ждущие решения владельца |
| [docs/sources.md](docs/sources.md) | внешние источники и ссылки, проверенные для документации |
| [BOARD.md](BOARD.md) | доска: ждёт решения, ожидают, в работе, приёмка, готово |
| [AGENTS.md](AGENTS.md) | правила работы агентов: инварианты, стек, процесс, гейт |
| [db/schema-draft.sql](db/schema-draft.sql) | черновик физической модели PostgreSQL |
| [apps/api/](apps/api/README.md) | каркас Go API: конфигурация, `/healthz`, команда миграций |
| [infrastructure/migrations/](infrastructure/migrations/README.md) | миграции схемы (goose, SQL-файлы + embed) |
| [infrastructure/docker/](infrastructure/docker/README.md) | Dockerfile API и служебных команд |
| [compose.yaml](compose.yaml) | Compose-контур: PostgreSQL 19 + PostGIS, API, профиль `tools` для миграций |
| [fixtures/README.md](fixtures/README.md) | правила синтетических тестовых данных |
| `.dsh/skills/` | скиллы DSH: конвейер и доменные знания |
| [CONTRIBUTING.md](CONTRIBUTING.md) | как участвовать в разработке |
| [SECURITY.md](SECURITY.md) | как сообщать об уязвимостях |

## Стек

Go 1.27 · PostgreSQL 19 + PostGIS 3.7 · React 19.3 + TypeScript · Canvas/WebGL для дерева · Docker Compose. Telegram Mini App и bot используют тот же API. ИИ/OCR — отдельный Python-worker. Подробности и обоснования — в [архитектуре](docs/architecture/overview.md) и [ADR](docs/adr/decisions.md).

## Этапы

| Этап | Результат |
|---|---|
| Phase 1 — Core | Персоны, семьи, связи, события, интерактивное дерево, несколько деревьев, роли и приватность, история, backup, базовый PDF/SVG |
| Phase 2 — Research | Источники и доказательства, архивы и документы, исторические места и карта, Immich, первые инструменты исследователя |
| Phase 3 — Collaboration & AI | Мастер-ветви, подписки и синхронизация, конфликты, Telegram, OCR/HTR/STT/LLM с подтверждением человеком |
| Phase 4 — Publishing | Публичные деревья, родословные книги, расширенный PDF/SVG, библиография, шаблоны публикаций |
| Phase 5 — Ecosystem | Архивные интеграции, внешние исследовательские сервисы, Photo Lab, расширенные алгоритмы доказательств |

## Об авторе

LINORIAN — открытый проект авторской технологической экосистемы **HORHI**. HORHI даёт проекту происхождение и инженерную среду, LINORIAN остаётся самостоятельным продуктом со своей идентичностью и сообществом.

Продукт создаётся при помощи ИИ: агенты пишут код, тесты и документацию, архитектурные и продуктовые решения принимает владелец.

## English

**LINORIAN — Family & Lineage.**

*Explore your lineage. Preserve your heritage.*

LINORIAN is an open-source Genealogical Knowledge Management System (GKMS). It goes beyond traditional family tree builders by connecting people, relationships, historical events, facts, sources, evidence, places, documents and media into a structured genealogical knowledge base.

Built for genealogical research, collaborative family history and long-term preservation of historical knowledge.

- Evidence-based genealogy
- Source and citation management
- Privacy and data ownership
- Collaborative research
- Human-approved AI assistance
- Self-hosted deployment
- Open and extensible architecture

**LINORIAN is more than a family tree. It is a knowledge base for generations.**

An open-source project by HORHI.

## Лицензия

GNU AGPL-3.0-or-later — в [LICENSE](LICENSE) лежит полный официальный текст лицензии и уведомление об авторстве (© 2026 HORHI).
