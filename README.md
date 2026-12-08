# HORHI Genealogy

Открытая генеалогическая платформа: дерево как система знаний, а не картинка. Персона, семейный союз, связь, событие, факт с источником и доказательством, историческое место, медиа — и всё это с историей изменений, приватностью живых персон и установкой на своём сервере.

Цель — уйти от подписки на коммерческий сервис: данные переносимы, код открыт, развёртывание своим Docker Compose.

## Состояние

Этап 0 (Foundation) не начат. Проект заведён по [архитектуре и ТЗ v0.1](docs/architecture/TZ-v0.1.docx); что делается и что ждёт решения — на [доске](BOARD.md).

## Быстрый старт

```
copy .env.example .env          # заполнить POSTGRES_PASSWORD и SESSION_SECRET
pwsh -File scripts/check-env.ps1 # что установлено, чего не хватает
docker compose up -d postgres   # база с PostGIS
pwsh -File scripts/gate.ps1     # гейт: сборка, тесты, typecheck, compose
```

Перед этим нужны Go и Docker — состав окружения и точные команды установки в [docs/setup.md](docs/setup.md).

## Что где лежит

| Путь | Что внутри |
|---|---|
| [AGENTS.md](AGENTS.md) | правила работы агентов: инварианты, стек, процесс, гейт |
| [docs/architecture/TZ-v0.1.docx](docs/architecture/TZ-v0.1.docx) | исходное ТЗ (Word), [текстовая выжимка](docs/architecture/TZ-v0.1.txt) |
| [docs/requirements.md](docs/requirements.md) | FR/NFR/OD списком, с приоритетами и ссылками на разделы ТЗ |
| [docs/adr/decisions.md](docs/adr/decisions.md) | архитектурные решения ADR-001…ADR-010 |
| [docs/process.md](docs/process.md) | процесс «Цех»: пять шагов от вопроса до merge |
| [docs/specs/](docs/specs/) | спеки задач `EP-NNN-*.md` и шаблон |
| [BOARD.md](BOARD.md) | доска: ждёт решения, ожидают, в работе, приёмка, готово |
| [SPEC.md](SPEC.md) | границы продукта: что в MVP, чего не делаем |
| [PLAN.md](PLAN.md) | этапы 0–5, риски, ресурсы |
| `.dsh/skills/` | скиллы DSH: конвейер и доменные знания |
| [scripts/gate.ps1](scripts/gate.ps1) | гейт: сборка, тесты, typecheck, compose config |

## Стек

Go 1.27 · PostgreSQL 19 + PostGIS 3.7 · React 19.3 + TypeScript · Canvas/WebGL для дерева · Docker Compose. Подробности и обоснования — в ТЗ и ADR.

## Лицензия

Рекомендация ТЗ — AGPL-3.0-or-later; юридическое утверждение до публичного релиза не выполнено (см. OD в ТЗ).
