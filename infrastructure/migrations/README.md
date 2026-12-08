# infrastructure/migrations — миграции схемы

Версионируемые миграции PostgreSQL LINORIAN (goose, SQL-файлы), применяемые и откатываемые на чистой базе.

**Статус:** первые служебные миграции готовы по [EP-001](../../docs/specs/EP-001-foundation.md): `00001_init` (триггер `updated_at`), `00002_app_user`, `00003_tree`; доменные — по этапам M2–M4. PostGIS пока не включается: в EP-001 нет геометрии, расширение появится вместе со справочником мест.

## Правила

- Одна миграция — одно логическое изменение; имя `NNNNN_<что>.sql`.
- Каждая миграция проверяется и вперёд, и назад на пустой базе и на копии предыдущей схемы.
- Модуль владеет своими таблицами: миграции чужого доменного модуля не правятся.
- Данные не удаляются без обратимости или протокола переноса.

## Команды

CLI goose (каталог и строка подключения задаются явно):

```
goose -dir infrastructure/migrations postgres "$env:DATABASE_URL" up
goose -dir infrastructure/migrations postgres "$env:DATABASE_URL" down
```

Без CLI, из образа API (миграции встроены через `embed.go` и `apps/api/cmd/migrate`):

```
docker compose --profile tools run --rm migrate up
docker compose --profile tools run --rm migrate down
```

## Границы

- [db/schema-draft.sql](../../db/schema-draft.sql) — черновик физической модели, а не миграция; в production не применяется.
- Изменение схемы, затрагивающее приватность, требует проверки каналов утечки.

Ссылки: [модель данных](../../docs/architecture/data-model.md), [ADR-002](../../docs/adr/decisions.md).
