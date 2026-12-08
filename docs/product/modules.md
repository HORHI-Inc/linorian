# Модули и навигация LINORIAN

Продуктовая структура: из каких модулей состоит LINORIAN, как они называются в интерфейсе и как соотносятся с доменными модулями backend. Названия модулей — продуктовая номенклатура; она не означает, что все функции войдут в первый релиз. Этапы — в [PLAN.md](../../PLAN.md).

## 1. Модули продукта

| Модуль | Назначение | Основные возможности |
|---|---|---|
| **LINORIAN Core** | Ядро платформы | Persons — персоны и варианты имён; Families — семейные союзы; Relationships — родственные связи; Events — жизненные и исторические события; Facts — факты и утверждения; Trees — независимые генеалогические деревья |
| **LINORIAN Tree** | Визуализация родственных связей | Interactive Tree; Ancestors & Descendants; Family Groups; Relationship Navigator; Timeline; Tree Comparison |
| **LINORIAN Research** | Исследовательская среда | Research Projects; Sources & Archives; Citations; Evidence; Hypotheses; Conflicts & Contradictions |
| **LINORIAN Places** | Историческая география | Historical Places; Place Names & Variants; Administrative Boundaries; Migration Routes; Historical Maps |
| **LINORIAN Archive** | Документы и материалы | Documents & Scans; Photos & Media; Archive Collections; Metadata; Citations & Attachments |
| **LINORIAN Collaboration** | Совместная работа | Members & Roles; Shared Trees; Master Branches; Change History; Merge & Conflict Review |
| **LINORIAN AI** | Исследовательский ИИ | OCR / HTR; Handwriting Recognition; Fact Extraction; Document Analysis; Source Comparison; Research Assistant |
| **LINORIAN Publishing** | Публикация и сохранение результатов | Family Book; Public Trees; PDF / SVG; GEDCOM; Bibliography; Native Archive & Backup |

## 2. Разделы интерфейса

Верхнеуровневая навигация рассчитана на исследователя, а не только на генеалога: человек должен понимать, куда положить найденный документ и где посмотреть, что уже проверено.

| Раздел | Назначение |
|---|---|
| Dashboard | Обзор деревьев, активности и исследований |
| My Trees | Управление генеалогическими деревьями |
| People | Каталог персон |
| Families | Семейные союзы и связи |
| Research | Исследовательские проекты |
| Sources | Источники и архивные материалы |
| Places | Исторические места и география |
| Media | Фотографии и документы |
| Collaboration | Участники и совместная работа |
| Publications | Книги, экспорт и публикации |
| Settings | Профиль, приватность, интеграции |

**Ключевое UX-решение:** у персоны есть собственная полноценная страница, объединяющая биографию, имена, события, связи, источники, доказательства, фотографии и историю изменений. Дерево — способ перейти к этой странице, а не замена ей.

## 3. Соответствие доменным модулям backend

Продуктовые модули — взгляд пользователя; код делится по доменным границам. Соответствие не один к одному, и это нормально: один доменный модуль обслуживает несколько экранов.

| Доменный модуль backend | Продуктовые модули |
|---|---|
| Identity & Access | Collaboration, Settings |
| Trees & Membership | Core (Trees), My Trees |
| Genealogy Core | Core, Tree, People, Families |
| Assertions & Evidence | Research, People |
| Places & Catalogs | Places |
| Media & Documents | Archive, Media |
| Branch Federation / Sync | Collaboration (Master Branches) |
| Integrations | Archive, Collaboration, Publishing |
| AI Workbench | AI, Research |
| Notifications / Telegram | Collaboration, Settings |
| Publishing & Books | Publishing |
| Administration & Audit | Settings, Dashboard |

Новый код кладётся в свой доменный модуль; межмодульные вызовы — через интерфейсы и события, а не через прямые обращения к чужим таблицам.

## 4. Этапы появления модулей

| Этап | Что появляется | Модули |
|---|---|---|
| Phase 1 — Core | Персоны, семьи, связи, события, дерево, несколько деревьев, роли, приватность, история, backup, PDF/SVG | Core, Tree (базово), Collaboration (роли и приватность), Publishing (экспорт) |
| Phase 2 — Research | Источники и доказательства, архивы и документы, исторические места, карта, Immich | Research, Archive, Places |
| Phase 3 — Collaboration & AI | Мастер-ветви, подписки и синхронизация, конфликты, Telegram, OCR/HTR/STT/LLM с подтверждением | Collaboration, AI |
| Phase 4 — Publishing | Публичные деревья, родословные книги, расширенный PDF/SVG, библиография, шаблоны | Publishing |
| Phase 5 — Ecosystem | Архивные интеграции, внешние исследовательские сервисы, Photo Lab, расширенные алгоритмы доказательств | все модули (расширение) |

## 5. Связанные документы

- [Бренд LINORIAN](brand.md)
- [Обзор продукта](overview.md)
- [PLAN.md](../../PLAN.md) — этапы, риски, ресурсы
- [SPEC.md](../../SPEC.md) — границы и стабильные решения
- [Функциональная архитектура](../architecture/functional-architecture.md)
