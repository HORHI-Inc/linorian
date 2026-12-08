# infrastructure/compose — профили развёртывания

Дополнительные Compose-файлы LINORIAN: профили для разработки, стенда и production поверх базового контура.

**Статус:** базовый [compose.yaml](../../compose.yaml) уже описывает PostgreSQL с PostGIS; профили появятся вместе с первым кодом.

## Что здесь будет

- `compose.dev.yaml` — локальная разработка с горячей перезагрузкой.
- `compose.stand.yaml` — стенд для приёмки и демонстраций.
- `compose.prod.yaml` — reverse-proxy, TLS, ограничения ресурсов, отдельные тома.
- Профили опциональных сервисов: Immich, мониторинг, AI-worker.

## Границы

- Секреты — только из `.env`/secret-файлов, никогда в репозитории.
- Один файл — один сценарий; не смешивать dev- и prod-настройки в одном профиле.

Ссылки: [инфраструктура](../../docs/architecture/infrastructure.md), [docs/setup.md](../../docs/setup.md).
