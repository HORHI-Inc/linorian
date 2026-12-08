# apps/web — React frontend

Браузерный интерфейс LINORIAN: React + TypeScript, desktop-first, i18n RU/EN, светлая и тёмная тема.

**Статус:** не начат. Появится по этапам [PLAN.md](../../PLAN.md) вслед за каркасом API.

## Что здесь будет

- Разделы: Dashboard, My Trees, People, Families, Research, Sources, Places, Media, Collaboration, Publications, Settings.
- Карточка персоны как полноценная страница: биография, имена, события, связи, источники, доказательства, фото, история изменений.
- Визуализация дерева на Canvas/WebGL с виртуализацией; DOM — только для карточек и оверлеев.
- Telegram Mini App использует тот же фронтенд и тот же API.

## Границы

- Никаких прямых запросов к БД и обхода API.
- Скрытые данные не попадают в DOM, подсказки, кэш и клиентские логи.
- Общие компоненты — в [packages/ui](../../packages/ui/README.md), клиент API — в [packages/api-client](../../packages/api-client/README.md).

Ссылки: [модули и навигация](../../docs/product/modules.md), [функциональная архитектура](../../docs/architecture/functional-architecture.md).
