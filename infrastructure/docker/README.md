# infrastructure/docker — образы и Dockerfile

Сборочные файлы LINORIAN: Dockerfile для API, воркеров, веб-приложения и вспомогательных сервисов.

**Статус:** не начат. Появится вместе с каркасом по [EP-001](../../docs/specs/EP-001-foundation.md).

## Что здесь будет

- Многоступенчатые сборки с минимальными runtime-образами.
- Отдельные цели для API, worker, web, telegram-bot и ai-worker.
- Непривилегированный пользователь, healthcheck, отсутствие секретов в слоях образа.

## Границы

- Параметры окружения — только через переменные и секреты, не через `ENV` со значениями.
- Compose-описания живут в корневом [compose.yaml](../../compose.yaml) и [infrastructure/compose](../compose/README.md), а не здесь.

Ссылки: [инфраструктура](../../docs/architecture/infrastructure.md).
