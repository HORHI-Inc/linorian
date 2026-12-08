-- +goose Up
-- Ядро генеалогии, шаг 4: журнал изменений доменных сущностей.
--
-- Каждое создание, правка и удаление персоны, имени, союза, связи и события
-- пишет строку в revision: кто (actor_user_id), что (entity_type, entity_id),
-- какое действие, значения до и после (before/after jsonb) и канал.
-- История только пополняется: строки не редактируются и не удаляются
-- приложением, поэтому внешних ключей на tree и app_user нет — идентификаторы
-- должны пережить удаление дерева или аккаунта (тот же принцип, что
-- у security_audit_event в 00005).
--
-- Запись выполняется в транзакции бизнес-операции (см.
-- apps/api/internal/platform/revision): откат операции откатывает и строку.
--
-- Поисковый GIN-индекс pg_trgm по person_name.full_text уже создан в 00006;
-- здесь он не дублируется.

CREATE TABLE revision (
    id bigserial PRIMARY KEY,
    tree_id uuid NOT NULL,
    actor_user_id uuid,
    entity_type text NOT NULL,
    entity_id uuid NOT NULL,
    action text NOT NULL,
    before jsonb,
    after jsonb,
    channel text NOT NULL DEFAULT 'api',
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT revision_action_valid
        CHECK (action IN ('create', 'update', 'delete'))
);

-- История сущности (свежие строки первыми) — основной запрос
-- GET /api/v1/revisions и порядок id DESC совпадает с порядком записи.
CREATE INDEX revision_tree_id_entity_type_entity_id_id_idx
    ON revision (tree_id, entity_type, entity_id, id DESC);

-- Лента изменений дерева по времени.
CREATE INDEX revision_tree_id_created_at_idx
    ON revision (tree_id, created_at DESC);

COMMENT ON TABLE revision IS
    'Неизменяемый журнал изменений доменных сущностей: актор, тип и id сущности, действие, before/after, канал. Строки только добавляются.';
COMMENT ON COLUMN revision.tree_id IS
    'Дерево изменённой сущности. Внешнего ключа нет: история переживает удаление дерева.';
COMMENT ON COLUMN revision.actor_user_id IS
    'Пользователь-актор; NULL — действие без учётной записи. Внешнего ключа нет: история переживает удаление аккаунта.';
COMMENT ON COLUMN revision.entity_type IS
    'Тип сущности: person, person_name, family_union, parent_child_link, genealogy_event и т. п.';
COMMENT ON COLUMN revision.entity_id IS
    'Идентификатор изменённой сущности.';
COMMENT ON COLUMN revision.action IS
    'Действие: create, update или delete.';
COMMENT ON COLUMN revision.before IS
    'Состояние сущности до изменения в JSON; NULL для create.';
COMMENT ON COLUMN revision.after IS
    'Состояние сущности после изменения в JSON; NULL для delete.';
COMMENT ON COLUMN revision.channel IS
    'Канал изменения: api по умолчанию; другие каналы появятся вместе с импортом и интеграциями.';

-- +goose Down
DROP TABLE IF EXISTS revision;
