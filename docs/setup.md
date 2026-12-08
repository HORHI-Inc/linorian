# Окружение разработки

Что нужно, чтобы гейт проверял код, а не пропускал его. Версии — из ТЗ v0.1; если в системе другая, фиксируем отклонение в `go.mod` и в конце этого файла.

## Что есть сейчас (проверено 2026-12-08)

| Инструмент | Состояние |
|---|---|
| Git | 2.56.1 — есть |
| Node | 24.20.0 — есть |
| npm | 11.19.0 — есть |
| Go | **нет** |
| Docker | **нет** |
| PowerShell | 5.1 — есть; PowerShell 7 (`pwsh`) — нет |

Без Go и Docker гейт зелёный формально: он пропускает backend и инфраструктуру и пишет «ещё не начато». Это не проверка.

## Установка

`winget` в системе есть. Команды — в обычном PowerShell от имени пользователя (UAC спросит только Docker Desktop).

```
winget install --id GoLang.Go -e
winget install --id Docker.DockerDesktop -e
```

PowerShell 7 ставить не обязательно, но удобно: скрипты проекта совместимы и с 5.1, и с 7.

```
winget install --id Microsoft.PowerShell -e
```

После установки **перезапустить терминал** (PATH обновляется при старте процесса) и проверить:

```
go version
docker --version
docker compose version
pwsh -v
```

Docker Desktop требует WSL2 и при первом запуске может попросить перезагрузку. Пока демон не запущен, `docker compose config` из гейта упадёт — это нормально до первого старта Docker Desktop.

## Проверка, что всё сошлось

```
pwsh -File scripts/gate.ps1
```

Если PowerShell 7 нет или политика выполнения запрещает скрипты — используйте обёртку, она сама поднимает Windows PowerShell с обходом политики для одного запуска:

```
scripts\gate.cmd
```

В выводе не должно быть строк «Go не найден» и «docker не найден». Секция «Пропущено» может содержать только «go.mod нет» / «apps/web/package.json нет» — до появления кода. Отдельный шаг `docs links` проверяет относительные ссылки в markdown: битая ссылка — такая же поломка, как упавший тест.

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

Готовятся в EP-001. Ожидаемый интерфейс:

```
goose -dir infrastructure/migrations postgres "$env:DATABASE_URL" up
goose -dir infrastructure/migrations postgres "$env:DATABASE_URL" down
```

## Документация

Проверить ссылки между документами, не запуская весь гейт:

```
pwsh -File scripts/check-docs.ps1
```

## Отклонения от ТЗ

| Что | Фактически | Почему |
|---|---|---|
| Go 1.27 | — | ещё не установлен |
| PostgreSQL 19 + PostGIS 3.7 | — | образ не проверен |
| Оболочка `pwsh` | Windows PowerShell 5.1 | PowerShell 7 не установлен; скрипты совместимы, для запуска есть `scripts\gate.cmd` |
