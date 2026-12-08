# Окружение разработки

Что нужно, чтобы гейт проверял код, а не пропускал его. Версии — из ТЗ v0.3; если в системе другая, фиксируем отклонение в `go.mod` и в конце этого файла.

## Что есть сейчас (проверено 2026-12-08)

| Инструмент | Состояние |
|---|---|
| Git | 2.56.1 — есть |
| Go | 1.27.5 — есть: переносной архив в `C:\Users\HORHI\Tools\go`, каталог `bin` в PATH пользователя |
| Node / npm | 24.20.0 / 11.19.0 — есть |
| Docker CLI | 29.10.1 — есть: переносной архив в `C:\Users\HORHI\Tools\docker\docker` |
| Docker Compose | 5.8.1 — плагин `%USERPROFILE%\.docker\cli-plugins\docker-compose.exe` |
| Демон Docker | **нет**: Docker Desktop не установлен, WSL2 не включён |
| PowerShell | 5.1 — есть; PowerShell 7 (`pwsh`) — нет |
| goose | v3.30.2 — `%USERPROFILE%\go\bin\goose.exe` |

Гейт уже проверяет backend по-настоящему: `go vet`, `go test`, `go build` и `docker compose config` (клиентская проверка конфигурации демона не требует). Пропускается только фронтенд — `apps/web/package.json` ещё нет. Контейнеры (`docker compose up`) и PostGIS не запустятся, пока не установлен и не запущен Docker Desktop; как проверить миграции и API без него — раздел «Проверка без Docker Desktop».

## Установка

`winget` в системе есть. Go и Docker CLI уже установлены; из этого раздела нужен только Docker Desktop для запуска контейнеров.

```
winget install --id GoLang.Go -e
winget install --id Docker.DockerDesktop -e
```

PowerShell 7 ставить не обязательно, но удобно: скрипты проекта совместимы и с 5.1, и с 7.

```
winget install --id Microsoft.PowerShell -e
```

Docker Desktop требует WSL2 и при первом запуске может попросить перезагрузку. `docker compose config` работает и без демона (это клиентская проверка), а `docker compose up` без запущенного демона упадёт — это нормально до первого старта Docker Desktop.

Если прав администратора нет, Go и Docker CLI ставятся переносными архивами: `go*.windows-amd64.zip` распаковать в `C:\Users\<user>\Tools\go`, `docker-*.zip` — в `C:\Users\<user>\Tools\docker`, `docker-compose-windows-x86_64.exe` положить в `%USERPROFILE%\.docker\cli-plugins\docker-compose.exe`; каталоги `go\bin` и `docker\docker` добавить в PATH пользователя. Демон так не появится — база останется недоступна.

goose ставится один раз (каталог `%USERPROFILE%\go\bin` должен быть в PATH):

```
go install github.com/pressly/goose/v3/cmd/goose@latest
```

После установки **перезапустить терминал** (PATH обновляется при старте процесса) и проверить:

```
go version
docker --version
docker compose version
goose --version
```

## Проверка, что всё сошлось

```
pwsh -File scripts/gate.ps1
```

Если PowerShell 7 нет или политика выполнения запрещает скрипты — используйте обёртку, она сама поднимает Windows PowerShell с обходом политики для одного запуска:

```
scripts\gate.cmd
```

В выводе не должно быть строк «Go не найден» и «docker не найден». Секция «Пропущено» может содержать только «apps/web/package.json нет» — фронтенд ещё не начат. Отдельный шаг `docs links` проверяет относительные ссылки в markdown: битая ссылка — такая же поломка, как упавший тест.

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

Без PowerShell 7 та же команда работает через `powershell -Command "docker compose exec ..."`; сама строка подключения от оболочки не зависит.

Если образ `postgis/postgis:19-3.7` не поднимается — это открытый риск из `PLAN.md`. Тогда: взять `postgis/postgis:18-3.7`, оформить новое решение файлом `docs/adr/ADR-NNN-*.md` (индекс `decisions.md` дополняется ссылкой) и обновить `compose.yaml`.

## Миграции

Схема поднимается и откатывается отдельной командой, а не при старте API. Миграции встроены в бинарник, поэтому исходники рядом не нужны:

```
go run ./apps/api/cmd/migrate up       # применить
go run ./apps/api/cmd/migrate down     # откатить последнюю
go run ./apps/api/cmd/migrate status   # состояние
go run ./apps/api/cmd/migrate version  # версия схемы
```

Через CLI goose (каталог тот же):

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
pwsh -File scripts/check-docs.ps1
```

## Отклонения от ТЗ

| Что | Фактически | Почему |
|---|---|---|
| Go 1.27 | 1.27.5 | установлен переносным архивом без прав администратора |
| PostgreSQL 19 + PostGIS 3.7 | образ `postgis/postgis:19-3.7` объявлен в Compose, локально не запускался; миграции проверены на PostgreSQL 19.0 без PostGIS | нет демона Docker и WSL2, установка требует администратора |
| Оболочка `pwsh` | Windows PowerShell 5.1 | PowerShell 7 не установлен; скрипты совместимы, для запуска есть `scripts\gate.cmd` |
