-- +goose Up
-- Дерево и участие в нём: минимальный каркас до появления доменных таблиц.
-- Роли участия временные: модель прав и ACL уточняется по OD-01 отдельной
-- задачей, поэтому CHECK перечисляет только базовый набор.
CREATE TABLE tree (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    owner_user_id uuid NOT NULL REFERENCES app_user(id) ON DELETE RESTRICT,
    visibility text NOT NULL DEFAULT 'private',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT tree_name_not_blank CHECK (btrim(name) <> ''),
    CONSTRAINT tree_visibility_valid CHECK (visibility IN ('private', 'public'))
);

CREATE INDEX tree_owner_user_id_idx ON tree (owner_user_id);

CREATE TRIGGER tree_set_updated_at
    BEFORE UPDATE ON tree
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE tree_member (
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    role text NOT NULL DEFAULT 'viewer',
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tree_id, user_id),
    CONSTRAINT tree_member_role_valid CHECK (role IN ('owner', 'admin', 'editor', 'viewer'))
);

CREATE INDEX tree_member_user_id_idx ON tree_member (user_id);

COMMENT ON TABLE tree IS
    'Дерево LINORIAN: владелец, видимость и служебные метки. Персоны появятся в миграциях Genealogy Core.';
COMMENT ON TABLE tree_member IS
    'Участие пользователя в дереве. Владелец дополнительно указан в tree.owner_user_id; роли временные до решения OD-01.';

-- +goose Down
DROP TABLE IF EXISTS tree_member;
DROP TABLE IF EXISTS tree;
