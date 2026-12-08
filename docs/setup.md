# Окружение разработки

Что нужно, чтобы гейт проверял код, а не пропускал его. Версии — из ТЗ v0.3; если в системе другая, фиксируем отклонение в `go.mod` и в конце этого файла.

## Что есть сейчас (проверено 2026-12-08)

| Инструмент | Состояние |
|---|---|
| Git | 2.56.1 — есть |
| Go | 1.27.5 — есть: переносной архив в `C:\Users\HORHI\Tools\go`, каталог `bin` в PATH пользователя |
| Node / npm | 24.20.0 / 11.19.0 — есть |
| Docker CLI | 29.10.1 — есть |
| Docker Compose | 5.8.1 — плагин `%USERPROFILE%\.docker\cli-plugins\docker-compose.exe` |
| Docker Desktop | 4.102.0 — установлен, демон работает (Linux), WSL2 включён |
| PowerShell | 7.7.0 (`pwsh`) и 5.1 — есть |
| goose | v3.30.2 — `%USERPROFILE%\go\bin\goose.exe` |
| PostgreSQL | 19.0 + PostGIS 3.7 — контейнер `postgis/postgis:19-3.7`, проверено `postgis_version()` |

Гейт проверяет backend по-настоящему: `go vet`, `go test`, `go build` и `docker compose config`. Пропускается только фронтенд — `apps/web/package.json` ещё нет. Контур Compose поднимается: база стартует, миграции применяются, API отвечает, смоук проходит.

## Установка

`winget` в системе есть; всё уже установлено. Повторить на новой машине:

```
winget install --id GoLang.Go -e
winget install --id Docker.DockerDesktop -e
winget install --id Microsoft.PowerShell -e
```

Docker Desktop требует WSL2: без него демон не стартует. Если WSL2 ещё не включён — `wsl --install` от администратора и перезагрузка.

Без прав администратора Go и Docker CLI ставятся переносными архивами: `go*.windows-amd64.zip` — в `C:\Users\<user>\Tools\go`, `docker-*.zip` — в `C:\Users\<user>\Tools\docker`, `docker-compose-windows-x86_64.exe` — в `%USERPROFILE%\.docker\cli-plugins\docker-compose.exe`; каталоги `go\bin` и `docker\docker` добавить в PATH пользователя. Демон так не появится — нужен Docker Desktop.

goose (каталог `%USERPROFILE%\go\bin` должен быть в PATH):

```
go install github.com/pressly/goose/v3/cmd/goose@latest
```

После установки **перезапустить терминал** (PATH обновляется при старте процесса) и проверить:

```
go version
docker --version
docker compose version
pwsh -v
goose --version
```

## Проверка, что всё сошлось

```
pwsh -File scripts/gate.ps1
```

Если PowerShell 7 нет или политика выполнения запрещает скрипты — обёртка поднимает Windows PowerShell с обходом политики на один запуск:

```
scripts\gate.cmd
```

В выводе не должно быть строк «Go не найден» и «docker не найден». Секция «Пропущено» может содержать только «apps/web/package.json нет» — фронтенд ещё не начат. Шаг `docs links` проверяет относительные ссылки в markdown: битая ссылка — такая же поломка, как упавший тест.

## Поднять базу

```
copy .env.example .env
# задать POSTGRES_PASSWORD, SESSION_SECRET
docker compose up -d postgres
docker compose ps
```

Порт публикуется из `.env` (`POSTGRES_PORT`, по умолчанию 5432). Том данных монтируется в `/var/lib/postgresql`: PostgreSQL 18+ хранит данные в подкаталоге с номером мажорной версии и не стартует, если смонтировать `.../data` — образ видит «чужой» том.

Проверка PostGIS:

```
docker compose exec postgres psql -U linorian -d linorian -c "select postgis_version();"
```

Ожидаемый ответ — `3.7 ...`; сервер — PostgreSQL 19.0.

Если образ `postgis/postgis:19-3.7` недоступен — взять `postgis/postgis:18-3.7`, оформить новое решение файлом `docs/adr/ADR-NNN-*.md` (индекс `decisions.md` дополняется ссылкой) и обновить `compose.yaml`.

## Миграции

Схема поднимается и откатывается отдельной командой, а не при старте API. Миграции встроены в бинарник:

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

## Смоук

Проверка живого стенда целиком: вход, деревья, участники, приглашения, права.

```
pwsh -File scripts/smoke.ps1
pwsh -File scripts/smoke.ps1 -BaseUrl http://127.0.0.1:8090
```

Скрипт создаёт синтетические учётные записи, проходит регистрацию, вход, создание дерева, приглашение и принятие, проверяет 403 у редактора и 401 без сессии, затем удаляет дерево. Персональные данные не используются. Требует запущенного API и применённых миграций.

## Документация

```
pwsh -File scripts/check-docs.ps1
```

## Отклонения от ТЗ

| Что | Фактически | Почему |
|---|---|---|
| Go 1.27 | 1.27.5 | установлен переносным архивом |
| PostgreSQL 19 + PostGIS 3.7 | 19.0 + PostGIS 3.7 в Compose | проверено на контейнере |
| Оболочка `pwsh` | PowerShell 7.7 и 5.1 | обёртки `scripts\gate.cmd` остаются для машин без PowerShell 7 |
