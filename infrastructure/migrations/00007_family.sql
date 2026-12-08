-- +goose Up
-- Ядро генеалогии, шаг 2: семейные союзы и связи родитель–ребёнок.
--
-- Союз (family_union) — самостоятельная сущность, а не поле персоны:
-- у человека бывает несколько браков и партнёрств, в том числе пересекающихся
-- по времени. Система предупреждает о противоречии, но не запрещает
-- исторически возможную ситуацию, поэтому проверки хронологии живут в сервисе.
-- Участники союза — family_partner; порядок задаёт position.
--
-- Связь родитель–ребёнок типизирована (biological, adoptive, step, ...)
-- и имеет степень достоверности. Дубликат одной и той же связи отклоняется
-- UNIQUE-ограничением, а связь персоны с самой собой — CHECK.
--
-- Мягкое удаление: deleted_at у союза и связи скрывает запись из API,
-- сохраняя историю и возможность восстановления. version у союза —
-- оптимистичная блокировка.
--
-- start_date_id и end_date_id ссылаются на date_expression, которая появится
-- в миграции 00008; внешние ключи добавляются там же после создания таблицы
-- дат.

CREATE TABLE family_union (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    kind text NOT NULL DEFAULT 'unknown',
    status text NOT NULL DEFAULT 'unknown',
    start_date_id uuid,
    end_date_id uuid,
    place_text text NOT NULL DEFAULT '',
    notes text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    version bigint NOT NULL DEFAULT 1,
    deleted_at timestamptz,
    CONSTRAINT family_union_kind_valid
        CHECK (kind IN ('marriage', 'partnership', 'cohabitation', 'unknown')),
    CONSTRAINT family_union_status_valid
        CHECK (status IN ('current', 'divorced', 'widowed', 'ended', 'unknown'))
);

-- Союзы дерева и фильтр «живые» (deleted_at IS NULL).
CREATE INDEX family_union_tree_id_idx ON family_union (tree_id);
CREATE INDEX family_union_tree_id_deleted_at_idx ON family_union (tree_id, deleted_at);

CREATE TRIGGER family_union_set_updated_at
    BEFORE UPDATE ON family_union
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE family_union IS
    'Семейный союз: брак, партнёрство или совместное проживание. Участники — family_partner, даты — date_expression.';
COMMENT ON COLUMN family_union.kind IS
    'Тип союза: marriage, partnership, cohabitation или unknown.';
COMMENT ON COLUMN family_union.status IS
    'Статус союза: current, divorced, widowed, ended или unknown.';
COMMENT ON COLUMN family_union.start_date_id IS
    'Дата начала союза (date_expression). Внешний ключ добавляется в 00008.';
COMMENT ON COLUMN family_union.end_date_id IS
    'Дата окончания союза (date_expression). Внешний ключ добавляется в 00008.';
COMMENT ON COLUMN family_union.place_text IS
    'Место союза свободным текстом; справочник мест появится в M4.';
COMMENT ON COLUMN family_union.version IS
    'Версия строки для оптимистичной блокировки: растёт при каждой правке.';

CREATE TABLE family_partner (
    union_id uuid NOT NULL REFERENCES family_union(id) ON DELETE CASCADE,
    person_id uuid NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    role text NOT NULL DEFAULT 'unknown',
    position integer NOT NULL DEFAULT 0,
    PRIMARY KEY (union_id, person_id),
    CONSTRAINT family_partner_role_valid
        CHECK (role IN ('partner', 'spouse', 'unknown'))
);

-- Обратный поиск: в каких союзах состоит персона. Первичный ключ покрывает
-- только (union_id, person_id), поэтому person_id индексируется отдельно.
CREATE INDEX family_partner_person_id_idx ON family_partner (person_id);

COMMENT ON TABLE family_partner IS
    'Участник семейного союза. Дерево участника выводится через person.tree_id и family_union.tree_id.';
COMMENT ON COLUMN family_partner.role IS
    'Роль в союзе: partner, spouse или unknown.';
COMMENT ON COLUMN family_partner.position IS
    'Порядок участника в союзе для стабильного показа; по умолчанию 0.';

CREATE TABLE parent_child_link (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    parent_id uuid NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    child_id uuid NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    kind text NOT NULL DEFAULT 'unknown',
    certainty text NOT NULL DEFAULT 'unknown',
    notes text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    CONSTRAINT parent_child_link_kind_valid
        CHECK (kind IN ('biological', 'adoptive', 'step', 'foster', 'guardian', 'donor', 'social', 'unknown')),
    CONSTRAINT parent_child_link_certainty_valid
        CHECK (certainty IN ('confirmed', 'probable', 'disputed', 'unknown')),
    CONSTRAINT parent_child_link_not_self
        CHECK (parent_id <> child_id),
    CONSTRAINT parent_child_link_unique
        UNIQUE (tree_id, parent_id, child_id, kind)
);

-- Связи дерева, родителя и ребёнка: три разных сценария чтения графа.
CREATE INDEX parent_child_link_tree_id_idx ON parent_child_link (tree_id);
CREATE INDEX parent_child_link_parent_id_idx ON parent_child_link (parent_id);
CREATE INDEX parent_child_link_child_id_idx ON parent_child_link (child_id);

CREATE TRIGGER parent_child_link_set_updated_at
    BEFORE UPDATE ON parent_child_link
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE parent_child_link IS
    'Типизированная связь родитель–ребёнок: вид связи и степень достоверности. Дубликаты отклоняются UNIQUE, связь с самим собой — CHECK.';
COMMENT ON COLUMN parent_child_link.kind IS
    'Вид связи: biological, adoptive, step, foster, guardian, donor, social или unknown.';
COMMENT ON COLUMN parent_child_link.certainty IS
    'Достоверность связи: confirmed, probable, disputed или unknown.';
COMMENT ON COLUMN parent_child_link.deleted_at IS
    'Мягкое удаление: строка остаётся в базе и истории, но скрыта из API.';

-- +goose Down
DROP TABLE IF EXISTS parent_child_link;
DROP TABLE IF EXISTS family_partner;
DROP TABLE IF EXISTS family_union;
