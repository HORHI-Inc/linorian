# apps/api — Go API

Единственный deployable backend LINORIAN: модульный монолит, REST `/api/v1`, OpenAPI-контракт, WebSocket/SSE для совместной работы.

**Статус:** не начат. Каркас появляется по спеке [EP-001](../../docs/specs/EP-001-foundation.md), доменные модули — по этапам [PLAN.md](../../PLAN.md).

## Что здесь будет

- `cmd/api` — точка входа, конфигурация, graceful shutdown.
- `internal/<модуль>` — доменные модули: Identity & Access, Trees & Membership, Genealogy Core, Assertions & Evidence, Places & Catalogs, Media & Documents, Branch Federation / Sync, Integrations, AI Workbench, Notifications / Telegram, Publishing & Books, Administration & Audit.
- Сгенерированный код sqlc и миграционные модели.

## Границы

- Долгие задачи (OCR, экспорт, синхронизация) выполняет [apps/worker](../worker/README.md), а не API.
- Схема БД меняется только миграциями в [infrastructure/migrations](../../infrastructure/migrations/README.md).
- Межмодульные вызовы — через интерфейсы и события; чужие таблицы не читаются напрямую.

Ссылки: [прикладная архитектура](../../docs/architecture/application-architecture.md), [ADR-001](../../docs/adr/decisions.md), [API-контракт](../../docs/api/api-design.md).
