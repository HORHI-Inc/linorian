# infrastructure/migrations — миграции схемы

Версионируемые миграции PostgreSQL LINORIAN (goose, SQL-файлы), применяемые и откатываемые на чистой базе.

**Статус:** не начат. Первые служебные миграции появляются по [EP-001](../../docs/specs/EP-001-foundation.md); доменные — по этапам M2–M4.

## Правила

- Одна миграция — одно логическое изменение; имя `NNNNN_<что>.sql`.
- Каждая миграция проверяется и вперёд, и назад на пустой базе и на копии предыдущей схемы.
- Модуль владеет своими таблицами: миграции чужого доменного модуля не правятся.
- Данные не удаляются без обратимости или протокола переноса.

## Команды

```
goose -dir infrastructure/migrations postgres "$env:DATABASE_URL" up
goose -dir infrastructure/migrations postgres "$env:DATABASE_URL" down
```

## Границы

- [db/schema-draft.sql](../../db/schema-draft.sql) — черновик физической модели, а не миграция; в production не применяется.
- Изменение схемы, затрагивающее приватность, требует проверки каналов утечки.

Ссылки: [модель данных](../../docs/architecture/data-model.md), [ADR-002](../../docs/adr/decisions.md).
