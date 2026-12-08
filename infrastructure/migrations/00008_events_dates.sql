-- +goose Up
-- Ядро генеалогии, шаг 3: даты и события.
--
-- Дата никогда не хранится одним полем DATE: историческая запись бывает
-- приблизительной, неполной или в другом календаре. date_expression хранит
-- исходную строку пользователя/документа (raw_text) всегда, а рядом —
-- точность, квалификатор, календарь и, если пересчёт безопасен, нижнюю
-- и верхнюю границы. Пересчёт выполняет приложение; база лишь проверяет,
-- что границы не перевёрнуты.
--
-- Эта миграция создаёт date_expression, поэтому именно здесь появляются
-- отложенные внешние ключи person.birth_date_id/death_date_id и
-- family_union.start_date_id/end_date_id из 00006/00007: ON DELETE SET NULL,
-- чтобы удаление выражения даты не уносило персону или союз.
--
-- Событие (genealogy_event) — что произошло: тип, дата, место свободным
-- текстом, описание. Участники (event_participant) получают роль; дерево
-- участника и события проверяет сервис.

CREATE TABLE date_expression (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    raw_text text NOT NULL,
    calendar text NOT NULL DEFAULT 'unknown',
    precision text NOT NULL DEFAULT 'unknown',
    qualifier text NOT NULL DEFAULT 'unknown',
    earliest_date date,
    latest_date date,
    comment text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT date_expression_calendar_valid
        CHECK (calendar IN ('gregorian', 'julian', 'unknown')),
    CONSTRAINT date_expression_precision_valid
        CHECK (precision IN ('day', 'month', 'year', 'decade', 'century', 'unknown')),
    CONSTRAINT date_expression_qualifier_valid
        CHECK (qualifier IN ('exact', 'about', 'before', 'after', 'between', 'unknown')),
    CONSTRAINT date_expression_range_valid
        CHECK (earliest_date IS NULL OR latest_date IS NULL OR earliest_date <= latest_date)
);

CREATE INDEX date_expression_tree_id_idx ON date_expression (tree_id);

COMMENT ON TABLE date_expression IS
    'Генеалогическое выражение даты: исходная строка, календарь, точность, квалификатор и нормализованный интервал. Исходная строка не теряется никогда.';
COMMENT ON COLUMN date_expression.raw_text IS
    'Исходная строка пользователя или документа («около 1850», «до 1917 года»); хранится всегда.';
COMMENT ON COLUMN date_expression.calendar IS
    'Календарь: gregorian, julian или unknown. Старый/новый стиль не пересчитывается молча.';
COMMENT ON COLUMN date_expression.precision IS
    'Точность: day, month, year, decade, century или unknown.';
COMMENT ON COLUMN date_expression.qualifier IS
    'Квалификатор: exact, about, before, after, between или unknown.';
COMMENT ON COLUMN date_expression.earliest_date IS
    'Нижняя граница интервала; NULL — граница не выведена.';
COMMENT ON COLUMN date_expression.latest_date IS
    'Верхняя граница интервала; NULL — граница не выведена.';
COMMENT ON COLUMN date_expression.comment IS
    'Комментарий к преобразованию даты; пусто — комментария нет.';

CREATE TABLE genealogy_event (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    kind text NOT NULL,
    custom_kind text NOT NULL DEFAULT '',
    date_id uuid REFERENCES date_expression(id) ON DELETE SET NULL,
    place_text text NOT NULL DEFAULT '',
    description text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    version bigint NOT NULL DEFAULT 1,
    deleted_at timestamptz,
    CONSTRAINT genealogy_event_kind_valid
        CHECK (kind IN ('birth', 'death', 'marriage', 'divorce', 'residence',
                        'education', 'occupation', 'military', 'migration',
                        'award', 'custom'))
);

-- События дерева и выборка по типу (хронология жизни, срезы).
CREATE INDEX genealogy_event_tree_id_idx ON genealogy_event (tree_id);
CREATE INDEX genealogy_event_tree_id_kind_idx ON genealogy_event (tree_id, kind);

CREATE TRIGGER genealogy_event_set_updated_at
    BEFORE UPDATE ON genealogy_event
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE genealogy_event IS
    'Событие дерева: тип, дата, место свободным текстом, описание. Мягко удаляется через deleted_at.';
COMMENT ON COLUMN genealogy_event.kind IS
    'Тип события: birth, death, marriage, divorce, residence, education, occupation, military, migration, award или custom.';
COMMENT ON COLUMN genealogy_event.custom_kind IS
    'Название пользовательского типа; заполняется при kind = custom.';
COMMENT ON COLUMN genealogy_event.date_id IS
    'Дата события (date_expression); NULL — дата не указана. При удалении даты обнуляется.';
COMMENT ON COLUMN genealogy_event.place_text IS
    'Место события свободным текстом; справочник мест появится в M4.';
COMMENT ON COLUMN genealogy_event.version IS
    'Версия строки для оптимистичной блокировки: растёт при каждой правке.';

CREATE TABLE event_participant (
    event_id uuid NOT NULL REFERENCES genealogy_event(id) ON DELETE CASCADE,
    person_id uuid NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    role text NOT NULL,
    position integer NOT NULL DEFAULT 0,
    PRIMARY KEY (event_id, person_id, role),
    CONSTRAINT event_participant_role_valid
        CHECK (role IN ('subject', 'spouse', 'child', 'parent', 'witness', 'officiant', 'other'))
);

-- Обратный поиск: в каких событиях участвовала персона. Первичный ключ
-- покрывает только (event_id, person_id, role), поэтому person_id
-- индексируется отдельно.
CREATE INDEX event_participant_person_id_idx ON event_participant (person_id);

COMMENT ON TABLE event_participant IS
    'Участник события с ролью. Дерево участника выводится через person.tree_id и genealogy_event.tree_id.';
COMMENT ON COLUMN event_participant.role IS
    'Роль в событии: subject, spouse, child, parent, witness, officiant или other.';
COMMENT ON COLUMN event_participant.position IS
    'Порядок участника в событии для стабильного показа; по умолчанию 0.';

-- Отложенные внешние ключи на date_expression: в 00006/00007 таблицы дат
-- ещё не было. ON DELETE SET NULL оставляет персону/союз без даты, а не
-- удаляет их вместе с выражением даты.
ALTER TABLE person
    ADD CONSTRAINT person_birth_date_id_fkey
        FOREIGN KEY (birth_date_id) REFERENCES date_expression(id) ON DELETE SET NULL,
    ADD CONSTRAINT person_death_date_id_fkey
        FOREIGN KEY (death_date_id) REFERENCES date_expression(id) ON DELETE SET NULL;

ALTER TABLE family_union
    ADD CONSTRAINT family_union_start_date_id_fkey
        FOREIGN KEY (start_date_id) REFERENCES date_expression(id) ON DELETE SET NULL,
    ADD CONSTRAINT family_union_end_date_id_fkey
        FOREIGN KEY (end_date_id) REFERENCES date_expression(id) ON DELETE SET NULL;

-- +goose Down
-- Сначала снимаем внешние ключи на date_expression, иначе DROP TABLE дат
-- упрётся в зависимость. Порядок обратный накату.
ALTER TABLE family_union DROP CONSTRAINT IF EXISTS family_union_start_date_id_fkey;
ALTER TABLE family_union DROP CONSTRAINT IF EXISTS family_union_end_date_id_fkey;

ALTER TABLE person DROP CONSTRAINT IF EXISTS person_birth_date_id_fkey;
ALTER TABLE person DROP CONSTRAINT IF EXISTS person_death_date_id_fkey;

DROP TABLE IF EXISTS event_participant;
DROP TABLE IF EXISTS genealogy_event;
DROP TABLE IF EXISTS date_expression;
