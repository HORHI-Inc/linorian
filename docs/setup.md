# Окружение разработки

Что нужно, чтобы гейт проверял код, а не пропускал его. Версии — из ТЗ v0.1; отклонения фиксируются в конце этого файла.

## Состав окружения

| Инструмент | Зачем | Версия |
|---|---|---|
| Git | репозиторий | 2.56+ |
| Go | backend | 1.27 |
| Docker CLI + Compose | валидация `compose.yaml`, запуск базы | Compose v2+ |
| Docker Desktop (или иной демон) | `docker compose up` | — |
| Node.js + npm | frontend (появится позже) | 24 |
| PostgreSQL 19 | опционально, для проверки миграций без Docker | 19 |

PowerShell 7 не обязателен: скрипты проекта работают и в Windows PowerShell 5.1, для этого есть обёртки `scripts\*.cmd`.

## Что установлено на машине разработки (проверено 2026-12-08)

| Инструмент | Состояние |
|---|---|
| Git | 2.56.1 — есть |
| Node / npm | 24.20.0 / 11.19.0 — есть |
| Go | 1.27.5 — установлен переносным архивом в `C:\Users\HORHI\Tools\go`, каталог `bin` добавлен в пользовательский PATH |
| Docker CLI | 29.10.1 — установлен переносным архивом в `C:\Users\HORHI\Tools\docker\docker` |
| Docker Compose | 5.8.1 — плагин `%USERPROFILE%\.docker\cli-plugins\docker-compose.exe` |
| Демон Docker | **нет**: Docker Desktop не установлен, WSL2 не включён, установка требует прав администратора и перезагрузки |
| PowerShell | 5.1 — есть; PowerShell 7 (`pwsh`) — нет |
| goose | v3.30.2 — `%USERPROFILE%\go\bin\goose.exe` (ставится через `go install`) |

Важно: без демона Docker гейт проверяет синтаксис Compose (`docker compose config`), но `docker compose up` и PostGIS не работают. Как проверять миграции и API без Docker — раздел «Проверка без Docker Desktop».

## Установка

`winget` в системе есть. Команды — в обычном PowerShell от имени пользователя (UAC спросит Docker Desktop).

```
winget install --id GoLang.Go -e
winget install --id Docker.DockerDesktop -e
```

Docker Desktop требует WSL2; при первом запуске может понадобиться перезагрузка. Пока демон не запущен, `docker compose up` падает — это ожидаемо до первого старта Docker Desktop.

Если прав администратора нет, Go и Docker CLI ставятся переносными архивами: распаковать `go*.windows-amd64.zip` в `C:\Users\<user>\Tools\go`, `docker-*.zip` — в `C:\Users\<user>\Tools\docker`, а `docker-compose-windows-x86_64.exe` — в `%USERPROFILE%\.docker\cli-plugins\docker-compose.exe`; каталоги `go\bin` и `docker\docker` добавить в PATH пользователя. Демон так не появится — база останется недоступна.

После установки **перезапустить терминал** (PATH обновляется при старте процесса) и проверить:

```
go version
docker --version
docker compose version
```

goose ставится один раз:

```
go install github.com/pressly/goose/v3/cmd/goose@latest
```

## Проверка окружения и гейт

```
scripts\check-env.cmd            # что установлено, чего не хватает
scripts\gate.cmd                 # гейт: Go, frontend, compose, ссылки
```

В выводе гейта не должно быть строк «Go не найден» и «docker не найден». Секция «Пропущено» может содержать только «apps/web/package.json нет» — до появления фронтенда. Отдельный шаг `docs links` проверяет относительные ссылки в markdown: битая ссылка — такая же поломка, как упавший тест.

## Поднять базу

```
copy .env.example .env
# задать POSTGRES_PASSWORD, SESSION_SECRET
docker compose up -d postgres
docker compose ps
```

Проверка PostGIS:

```
docker compose exec postgres psql -U linorian -d linorian -c "select postgis_version();"
```

Если образ `postgis/postgis:19-3.7` не поднимается — это открытый риск из `PLAN.md`. Тогда: взять `postgis/postgis:18-3.7`, оформить новое решение файлом `docs/adr/ADR-NNN-*.md` (индекс `decisions.md` дополняется ссылкой) и обновить `compose.yaml`.

## Миграции

Схема поднимается и откатывается отдельной командой, а не при старте API. Миграции встроены в бинарник, поэтому исходники рядом не нужны.

```
go run ./apps/api/cmd/migrate up       # применить
go run ./apps/api/cmd/migrate down     # откатить последнюю
go run ./apps/api/cmd/migrate status   # состояние
go run ./apps/api/cmd/migrate version  # версия схемы
```

Через CLI goose (тот же каталог):

```
goose -dir infrastructure/migrations postgres "$env:DATABASE_URL" up
goose -dir infrastructure/migrations postgres "$env:DATABASE_URL" down
```

В контейнерах — профиль `tools`:

```
docker compose --profile tools run --rm migrate up
docker compose --profile tools run --rm migrate down
```

## Запуск API и healthz

```
go run ./apps/api/cmd/api
curl http://localhost:8080/healthz
```

Ожидаемый ответ — `{"status":"ok","version":"dev"}`; при недоступной базе — `503` и `{"status":"unavailable",...,"reason":"database"}`. Подробности ошибки базы уходят в лог, наружу не отдаются.

## Проверка без Docker Desktop

Демона Docker на машине нет, поэтому схему и API можно проверить на локальном PostgreSQL 19 (PostGIS в EP-001 не нужен). Один раз:

```
initdb -D C:\Users\<user>\Tools\pgdata -U postgres -A trust -E UTF8
pg_ctl -D C:\Users\<user>\Tools\pgdata -o "-p 5433" -l C:\Users\<user>\Tools\pg.log start
psql -h 127.0.0.1 -p 5433 -U postgres -c "create role linorian login password 'linorian';" -c "create database linorian owner linorian;"
```

В `.env` тогда задать `POSTGRES_PORT=5433`. Дальше — `migrate up/down`, `go run ./apps/api/cmd/api`, проверка `/healthz`. Появится Docker Desktop — этот стенд не нужен, канонический путь остаётся через Compose.

## Документация

Проверить ссылки между документами, не запуская весь гейт:

```
scripts\gate.cmd -SkipDocker
```

## Отклонения от ТЗ

| Что | Фактически | Почему |
|---|---|---|
| Go 1.27 | 1.27.5 | установлен переносным архивом без прав администратора |
| PostgreSQL 19 + PostGIS 3.7 | образ `postgis/postgis:19-3.7` объявлен в Compose, локально не запускался; миграции проверены на PostgreSQL 19.0 без PostGIS | нет демона Docker и WSL2, установка требует администратора |
| Оболочка `pwsh` | Windows PowerShell 5.1 | PowerShell 7 не установлен; скрипты совместимы, для запуска есть `scripts\*.cmd` |
