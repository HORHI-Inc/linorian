# EP-002 — Актуализация документации LINORIAN и каркас монорепозитория

Статус: приёмка · Автор: lead · Дата: 2026-12-08 · Связанные требования: NFR-012, NFR-013, NFR-014, FR-045

## 1. Цель и границы

Привести документацию проекта в соответствие с двумя источниками: пакетом документации Genealogy_Documentation_v0.3 и бренд-паспортом LINORIAN. Переименовать продукт во всех документах, конфигурации, скриптах и скиллах, собрать единый набор ADR и создать каркас монорепозитория из §9 бренд-паспорта.

**Вне границ:** прикладной код, схема БД в виде миграций, реальные CI-прогоны, публикация репозитория, настройка удалённого Git.

## 2. Решения опроса

Владелец ответил на два вопроса до начала работ.

- **Язык документации — русский.** Пакет v0.3 переводится целиком; латиницей остаются технические имена, контракты, ID, наименования технологий, а также `LICENSE` и `openapi.yaml` (юридический текст и машинный контракт).
- **Объём — документация + каркас монорепозитория из §9.** Каталоги `apps/`, `packages/`, `infrastructure/` создаются с README, описывающими границы; код в них не появляется.
- **Имя продукта — LINORIAN** (латиницей, всегда). HORHI — авторская и технологическая экосистема, HORHILABS — инфраструктура. Доменный модуль `Genealogy Core` сохраняет имя.

## 3. Шаги

1. **Структура.** Каталоги `apps/{web,api,worker,telegram-bot,ai-worker}`, `packages/{ui,genealogy,api-client,shared}`, `infrastructure/{docker,compose,migrations,monitoring}`, `db/`, `tests/`, `docs/{product,architecture,api,integrations,migration,requirements,adr,development,specs}`.
2. **Бренд.** `docs/product/brand.md` (паспорт бренда), `overview.md` (Product Overview v1.0), `modules.md` (модули, навигация, соответствие доменным модулям).
3. **Импорт документации v0.3.** Архитектура (8 документов), API-контракт, интеграции (4), миграция MyHeritage, SRS, открытые вопросы, внешние источники, правила фикстур, черновик схемы БД.
4. **ADR.** Единый набор ADR-001…ADR-015 из двух источников (ТЗ v0.1 и документация v0.3), `decisions.md` — индекс.
5. **Процесс.** Слияние `docs/process.md` и `docs/development/cex-process.md` v0.3 в один документ «Цех (CEX)»; `docs/development/cex-agent-guide.md` — подробная инструкция; `docs/development/README.md` — индекс.
6. **Верхний уровень.** `README.md`, `AGENTS.md`, `SPEC.md`, `PLAN.md`, `BOARD.md`, `LICENSE`, `CONTRIBUTING.md`, `SECURITY.md`.
7. **Переименование.** Скрипты, `compose.yaml`, `.env.example`, CI, скиллы `.dsh/skills/`, спеки, `docs/setup.md`.
8. **Проверки.** Новый `scripts/check-docs.ps1` (относительные ссылки), шаг `docs links` в гейте, `scripts/gate.cmd` для окружений без PowerShell 7.

## 4. Критерии готовности

- [x] В репозитории нет имени продукта «HORHI Genealogy»; «Genealogy» остаётся только как название доменного модуля, имя пакета `packages/genealogy` и термин «Genealogy & Heritage».
- [x] Все документы пакета v0.3 переведены и лежат по новой структуре; ни одно требование, ограничение и открытый вопрос не потеряны.
- [x] `scripts/check-docs.ps1` находит 0 битых относительных ссылок.
- [x] `scripts/gate.ps1` проходит: backend и frontend пропущены с явной причиной, `docs links` — зелёный, compose-проверка недоступна без Docker (причина названа).
- [x] Каркас монорепозитория создан, у каждого каталога есть README с границами.
- [x] `LICENSE` содержит уведомление AGPL-3.0-or-later и требование добавить полный текст до публикации.
- [x] [BOARD.md](../../BOARD.md) обновлён, статусы отражают реальность.

## 5. Чего не трогаем

- Исходное ТЗ `docs/architecture/TZ-v0.1.docx` и его текстовая выжимка — остаются как исторический источник.
- Черновик схемы `db/schema-draft.sql` — копируется без изменения SQL-кода (переведена только шапка).
- `openapi.yaml` — контракт перенесён как есть; переименованы только заголовок, описание и имя cookie.
- Решения владельца из `SPEC.md` не меняются без отдельного решения.

## 6. Владение файлами

| Часть | Что затронуто |
|---|---|
| brand/docs | `docs/product/**`, `docs/architecture/**`, `docs/api/**`, `docs/integrations/**`, `docs/migration/**`, `docs/requirements/**`, `docs/adr/**`, `docs/development/**`, `docs/open-questions.md`, `docs/sources.md` |
| top-level | `README.md`, `AGENTS.md`, `SPEC.md`, `PLAN.md`, `BOARD.md`, `LICENSE`, `CONTRIBUTING.md`, `SECURITY.md`, `.gitignore`, `.env.example`, `compose.yaml` |
| skeleton | `apps/**`, `packages/**`, `infrastructure/**`, `tests/README.md`, `db/README.md`, `fixtures/README.md` |
| tooling | `scripts/gate.ps1`, `scripts/check-env.ps1`, `scripts/check-docs.ps1`, `scripts/gate.cmd`, `.github/workflows/ci.yml`, `.dsh/skills/**`, `docs/specs/**`, `docs/setup.md` |

## 7. Журнал

| Дата | Что | Кто |
|---|---|---|
| 2026-12-08 | создана | lead |
| 2026-12-08 | документы v0.3 переведены, структура собрана, имя продукта заменено, гейт и проверка ссылок зелёные | lead |
