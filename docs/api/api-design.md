# Соглашения по проектированию API

## Контракт

- REST/JSON API по пути `/api/v1`.
- Источник контракта — OpenAPI 3.1 (версия контракта 0.2.0), файл [openapi.yaml](openapi.yaml).
- Аутентификация: защищённая сессионная cookie для браузера и Telegram Mini App, а также необязательные API-токены с ограниченными областями действия (scopes) для интеграций.
- Авторизация: каждый эндпоинт в границах дерева проверяет `tree_id`, роль участника, видимость объекта и права на поля и медиа.
- Пагинация: курсорная; размер результата ограничен.
- Конкурентный доступ: у каждого изменяемого ресурса есть версия; запись требует `If-Match` или версии в теле запроса.
- Идемпотентность: `Idempotency-Key` для создания, импорта, загрузок и команд внешних webhook.
- Длительные задачи возвращают `202 Accepted` с ID задачи; статус опрашивается или приходит по подписке.
- Ошибки передаются как `application/problem+json` со стабильными кодами ошибок.

## Эндпоинт графа

`GET /trees/{treeId}/graph` принимает центральную персону, ограниченную глубину предков и потомков, флаги включения связей и необязательные `viewport` и `cursor`. Возвращаются узлы и типизированные рёбра только для разрешённого среза. Эндпоинт не должен отдавать все 99 000 узлов, если не запрошен явный административный экспорт.

## Маршруты основных ресурсов

- `/auth/*`, `/users/me`, `/users/me/telegram-link`
- `/trees`, `/trees/{treeId}`, `/trees/{treeId}/members`
- `/trees/{treeId}/persons`, `/persons/{personId}/names`, `/persons/{personId}/events`
- `/trees/{treeId}/family-unions`, `/family-unions/{unionId}/partners`
- `/trees/{treeId}/parent-child-links`
- `/trees/{treeId}/assertions`, `/assertions/{assertionId}/evidence`
- `/trees/{treeId}/sources`, `/sources/{sourceId}/citations`
- `/trees/{treeId}/places`, `/trees/{treeId}/catalogs`
- `/trees/{treeId}/media`, `/media/{mediaId}`
- `/trees/{treeId}/branches/subscriptions`, `/subscriptions/{subscriptionId}/changes`
- `/trees/{treeId}/imports`, `/trees/{treeId}/imports/{batchId}/report`, `/trees/{treeId}/imports/{batchId}/commit`
- `/trees/{treeId}/assertions`, `/trees/{treeId}/assertions/{assertionId}/evidence`
- `/trees/{treeId}/sources`, `/trees/{treeId}/sources/{sourceId}/citations`
- `/trees/{treeId}/media/uploads`, `/trees/{treeId}/interviews`, `/trees/{treeId}/reminder-rules`
- `/trees/{treeId}/persons/{personId}/publication`, `/public/trees/{publicTreeSlug}/persons/{personSlug}`
- `/trees/{treeId}/branches/subscriptions/{subscriptionId}/changes`
- `/users/me/notifications`, `/users/me/telegram-link`, `/users/me/telegram-link-code`
- `/jobs/{jobId}`, `/admin/*`

## Проверки безопасности

- Никогда не доверять ID дерева от клиента без проверки членства и авторизации.
- Не раскрывать существование скрытой персоны разными сообщениями об ошибке.
- Публичные маршруты используют отдельный путь запросов и возвращают только явно опубликованных умерших персон.
- Одни и те же правила скрытия данных действуют для графа, поиска, Telegram, PDF/SVG, генерации книги и формирования AI-контекста.

## Границы API

Публичный REST API предназначен для аутентифицированного браузера, Telegram Mini App и одобренных внешних клиентов. Telegram-бот получает обновления Bot API через собственный адаптер и вызывает те же прикладные сценарии (use cases); команды бота не обходят авторизацию по дереву. Внутренние эндпоинты воркеров не публикуются как маршруты публичного API.

Загрузка медиа идёт через короткоживущий URL или локальный эндпоинт загрузки; длительные задачи OCR/STT/импорта возвращают ID задачи. Сырые байты медиа не передаются через общие JSON-эндпоинты. Чтение публичного профиля идёт отдельным путём запросов и должно скрывать каждого неопубликованного или не умершего родственника, включая контекст графа и производные сводки.

Контракт OpenAPI — базовая линия: тела запросов и ответов для всех эндпоинтов должны быть полностью описаны до реализации, а ломающие изменения требуют версионированного пути API или документированного окна миграции.
