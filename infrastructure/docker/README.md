# infrastructure/docker — образы и Dockerfile

Сборочные файлы LINORIAN: Dockerfile для API, воркеров, веб-приложения и вспомогательных сервисов.

**Статус:** `Dockerfile.api` собирает `api` и `migrate` из одного Go-модуля; отдельные образы worker, web, telegram-bot и ai-worker появятся вместе с их кодом.

## Что здесь будет

- Многоступенчатые сборки с минимальными runtime-образами.
- Отдельные цели для API, worker, web, telegram-bot и ai-worker.
- Непривилегированный пользователь, healthcheck, отсутствие секретов в слоях образа.

## Границы

- Параметры окружения — только через переменные и секреты, не через `ENV` со значениями.
- Compose-описания живут в корневом [compose.yaml](../../compose.yaml) и [infrastructure/compose](../compose/README.md), а не здесь.

Ссылки: [инфраструктура](../../docs/architecture/infrastructure.md).
