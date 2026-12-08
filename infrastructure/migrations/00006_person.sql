-- +goose Up
-- Ядро генеалогии, шаг 1: персона и варианты её имени.
--
-- Персона — узел дерева, а не строка «ФИО». Полное имя живёт в отдельных
-- записях person_name: у одного человека бывают имя при рождении, фамилия
-- в браке, вариант написания латиницей, религиозное имя. Поиск идёт по всем
-- вариантам сразу (person_name.full_text).
--
-- Мягкое удаление: deleted_at скрывает запись из API, но сохраняет связи,
-- имена и историю; физически строку удаляет только отдельная административная
-- операция. version — оптимистичная блокировка: UPDATE выполняется с условием
-- `WHERE id = $1 AND version = $2` и увеличивает version на единицу.
--
-- birth_date_id и death_date_id ссылаются на date_expression, которая
-- появится в миграции 00008. Внешние ключи на неё добавляются там же, после
-- создания таблицы дат: 00006 должна применяться до 00008, а откат идёт
-- по одной миграции назад.

-- Поиск по именам опирается на pg_trgm: ILIKE по full_text использует
-- GIN-индекс с gin_trgm_ops. Расширение нужно уже здесь, потому что индекс
-- создаётся вместе с person_name. При откате расширение не удаляется:
-- его могли создать другие объекты, а IF NOT EXISTS делает повторный
-- накат безопасным.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE person (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    sex text NOT NULL DEFAULT 'unknown',
    living_status text NOT NULL DEFAULT 'unknown',
    visibility text NOT NULL DEFAULT 'tree',
    birth_date_id uuid,
    death_date_id uuid,
    notes text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    version bigint NOT NULL DEFAULT 1,
    deleted_at timestamptz,
    CONSTRAINT person_sex_valid
        CHECK (sex IN ('male', 'female', 'unknown')),
    CONSTRAINT person_living_status_valid
        CHECK (living_status IN ('living', 'deceased', 'unknown')),
    CONSTRAINT person_visibility_valid
        CHECK (visibility IN ('tree', 'private'))
);

-- Список персон дерева и фильтр «живые» (deleted_at IS NULL).
CREATE INDEX person_tree_id_idx ON person (tree_id);
CREATE INDEX person_tree_id_deleted_at_idx ON person (tree_id, deleted_at);

CREATE TRIGGER person_set_updated_at
    BEFORE UPDATE ON person
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE person IS
    'Персона дерева: пол, статус живости, видимость, ссылки на даты и версия для оптимистичной блокировки. ФИО хранится в person_name.';
COMMENT ON COLUMN person.tree_id IS
    'Дерево персоны; при удалении дерева персоны удаляются каскадом.';
COMMENT ON COLUMN person.sex IS
    'Пол: male, female или unknown (неизвестен или не указан).';
COMMENT ON COLUMN person.living_status IS
    'Живость: living, deceased или unknown. Неизвестный статус для публикации считается приватным.';
COMMENT ON COLUMN person.visibility IS
    'Видимость внутри дерева: tree — доступна участникам дерева, private — скрыта от них. Публикация умерших — отдельный механизм.';
COMMENT ON COLUMN person.birth_date_id IS
    'Дата рождения (date_expression). Внешний ключ добавляется в 00008.';
COMMENT ON COLUMN person.death_date_id IS
    'Дата смерти (date_expression). Внешний ключ добавляется в 00008.';
COMMENT ON COLUMN person.version IS
    'Версия строки для оптимистичной блокировки: растёт при каждой правке.';

CREATE TABLE person_name (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    person_id uuid NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    kind text NOT NULL,
    given text,
    surname text,
    patronymic text,
    language text NOT NULL DEFAULT '',
    script text NOT NULL DEFAULT '',
    is_preferred boolean NOT NULL DEFAULT false,
    full_text text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT person_name_kind_valid
        CHECK (kind IN ('birth', 'married', 'alias', 'patronymic', 'religious', 'other'))
);

-- Имена персоны, имена дерева и полнотекстовый поиск по нормализованной
-- строке (lowercase-конкатенация, которую заполняет приложение).
CREATE INDEX person_name_person_id_idx ON person_name (person_id);
CREATE INDEX person_name_tree_id_idx ON person_name (tree_id);
CREATE INDEX person_name_full_text_trgm_idx
    ON person_name USING gin (full_text gin_trgm_ops);

CREATE TRIGGER person_name_set_updated_at
    BEFORE UPDATE ON person_name
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE person_name IS
    'Варианты имени персоны: при рождении, в браке, псевдоним, отчество, религиозное имя. Одна персона может иметь несколько имён.';
COMMENT ON COLUMN person_name.tree_id IS
    'Дерево имени; дублирует person.tree_id для запросов в границах дерева.';
COMMENT ON COLUMN person_name.kind IS
    'Тип имени: birth, married, alias, patronymic, religious или other.';
COMMENT ON COLUMN person_name.given IS
    'Имя; NULL — неизвестно.';
COMMENT ON COLUMN person_name.surname IS
    'Фамилия; NULL — неизвестна.';
COMMENT ON COLUMN person_name.patronymic IS
    'Отчество; NULL — неизвестно.';
COMMENT ON COLUMN person_name.language IS
    'Язык имени (код или метка); пусто — не указан.';
COMMENT ON COLUMN person_name.script IS
    'Письменность имени (кириллица, латиница и т. п.); пусто — не указана.';
COMMENT ON COLUMN person_name.is_preferred IS
    'Предпочтительное имя персоны для показа; у персоны может быть не более одного, это проверяет сервис.';
COMMENT ON COLUMN person_name.full_text IS
    'Нормализованная строка для поиска (lowercase-конкатенация частей имени), заполняется приложением.';

-- +goose Down
-- Расширение pg_trgm намеренно не удаляется: оно могло существовать до этой
-- миграции или использоваться другими объектами. Индексы уходят вместе
-- с таблицами.
DROP TABLE IF EXISTS person_name;
DROP TABLE IF EXISTS person;
