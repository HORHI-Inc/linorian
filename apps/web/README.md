# apps/web — React frontend

Браузерный интерфейс LINORIAN: React 19 + TypeScript (strict) + Vite, desktop-first, светлая тема. Каркас EP-005: вход, деревья, страница дерева и карточка персоны.

**Статус:** каркас. Подробности запуска и устройства — [docs/development/web.md](../../docs/development/web.md).

## Запуск

```
npm install
npm run dev       # http://localhost:5173, /api проксируется на 127.0.0.1:8080
```

Проверки: `npm run typecheck`, `npm run test`, `npm run build`.

## Что уже есть

- Cookie-сессия: вход, выход, проверка `/users/me`, защита маршрутов.
- Список деревьев и создание дерева.
- Страница дерева: список персон и переходы в карточки (без canvas).
- Карточка персоны: шапка, вкладки «Информация / Источники / Фотографии», хронология событий, кнопка «В дерево».
- Типизированный клиент API и тесты на Vitest + Testing Library.

## Что дальше

- Визуализация дерева на Canvas/WebGL с виртуализацией; DOM — только для карточек и оверлеев.
- Форма добавления и редактирования персоны, связи и события.
- Источники, доказательства, медиа, места; тёмная тема и i18n RU/EN.
- Разделы Dashboard, My Trees, People, Families, Research, Sources, Places, Media, Collaboration, Publications, Settings.
- Telegram Mini App использует тот же фронтенд и тот же API.

## Границы

- Никаких прямых запросов к БД и обхода API.
- Скрытые данные не попадают в DOM, подсказки, кэш и клиентские логи.
- Общие компоненты — в [packages/ui](../../packages/ui/README.md), клиент API — в [packages/api-client](../../packages/api-client/README.md).

Ссылки: [модули и навигация](../../docs/product/modules.md), [функциональная архитектура](../../docs/architecture/functional-architecture.md), [правила работы агентов](../../AGENTS.md).
