-- +goose Up
-- Доступ к дереву: приглашения и аудит, затем единый набор ролей участия.

CREATE TABLE tree_invitation (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    email text NOT NULL DEFAULT '',
    role text NOT NULL,
    token_hash bytea NOT NULL,
    created_by uuid NOT NULL REFERENCES app_user(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    accepted_at timestamptz,
    accepted_by uuid REFERENCES app_user(id),
    revoked_at timestamptz,
    CONSTRAINT tree_invitation_role_valid
        CHECK (role IN ('tree_admin', 'editor', 'researcher', 'viewer')),
    CONSTRAINT tree_invitation_token_hash_unique UNIQUE (token_hash)
);

-- UNIQUE по token_hash уже создаёт индекс для поиска приглашения по ссылке,
-- поэтому второго индекса по этому столбцу нет. Список приглашений дерева
-- читается по (tree_id, created_at).
CREATE INDEX tree_invitation_tree_id_created_at_idx
    ON tree_invitation (tree_id, created_at);

COMMENT ON TABLE tree_invitation IS
    'Одноразовое приглашение в дерево по ссылке: роль, срок и след принятия. В базе только хэш токена.';
COMMENT ON COLUMN tree_invitation.email IS
    'Адрес приглашённого; пусто — приглашение по ссылке без привязки к адресу.';
COMMENT ON COLUMN tree_invitation.role IS
    'Роль, которую получит принявший: tree_admin, editor, researcher или viewer.';
COMMENT ON COLUMN tree_invitation.token_hash IS
    'SHA-256 токена приглашения (32 случайных байта base64url); сам токен есть только в ссылке. В базе только хэш.';
COMMENT ON COLUMN tree_invitation.accepted_at IS
    'Момент принятия; NULL — приглашение ещё не использовано. Приглашение одноразовое: повторное принятие отклоняется.';
COMMENT ON COLUMN tree_invitation.accepted_by IS
    'Пользователь, принявший приглашение; NULL до принятия.';
COMMENT ON COLUMN tree_invitation.revoked_at IS
    'Момент отзыва приглашения администратором дерева; NULL — приглашение в силе.';

CREATE TABLE security_audit_event (
    id bigserial PRIMARY KEY,
    -- Без внешних ключей: журнал неизменяем и должен переживать удаление
    -- дерева и пользователя, сохраняя исходные идентификаторы.
    tree_id uuid,
    actor_user_id uuid,
    action text NOT NULL,
    subject_type text NOT NULL DEFAULT '',
    subject_id text NOT NULL DEFAULT '',
    result text NOT NULL DEFAULT 'ok',
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Журнал дерева и журнал действий пользователя: свежие события первыми.
CREATE INDEX security_audit_event_tree_id_created_at_idx
    ON security_audit_event (tree_id, created_at DESC);
CREATE INDEX security_audit_event_actor_user_id_created_at_idx
    ON security_audit_event (actor_user_id, created_at DESC);

COMMENT ON TABLE security_audit_event IS
    'Аудит доступа LINORIAN: кто, что и с каким результатом сделал в дереве. Журнал только пополняется, строки не редактируются.';
COMMENT ON COLUMN security_audit_event.tree_id IS
    'Дерево события; NULL — действие вне дерева (например, вход). Внешнего ключа нет: после удаления дерева идентификатор сохраняется.';
COMMENT ON COLUMN security_audit_event.actor_user_id IS
    'Пользователь-актор; NULL — действие без учётной записи. Внешнего ключа нет: идентификатор сохраняется и после удаления аккаунта.';
COMMENT ON COLUMN security_audit_event.action IS
    'Код действия: tree.create, member.invite, auth.login, auth.login_failed и т. п.';
COMMENT ON COLUMN security_audit_event.subject_type IS
    'Тип объекта действия (tree, member, invitation); пусто — объект не указан.';
COMMENT ON COLUMN security_audit_event.subject_id IS
    'Идентификатор объекта действия в текстовом виде: uuid, email или название.';
COMMENT ON COLUMN security_audit_event.result IS
    'Результат действия: ok или отказ; конкретные значения задаёт вызывающий код.';
COMMENT ON COLUMN security_audit_event.metadata IS
    'Дополнительные детали события. Персональные данные сюда не попадают — только обезличенные метки.';

-- Роли участия: единый набор tree_admin / editor / researcher / viewer.
-- Владелец дерева по-прежнему задаётся tree.owner_user_id, а не ролью.
ALTER TABLE tree_member DROP CONSTRAINT tree_member_role_valid;

-- owner и admin сливаются в tree_admin: владелец остаётся владельцем
-- благодаря tree.owner_user_id, отдельная роль ему больше не нужна.
UPDATE tree_member SET role = 'tree_admin' WHERE role IN ('owner', 'admin');

ALTER TABLE tree_member
    ADD CONSTRAINT tree_member_role_valid
    CHECK (role IN ('tree_admin', 'editor', 'researcher', 'viewer'));

COMMENT ON TABLE tree_member IS
    'Участие пользователя в дереве: роль tree_admin/editor/researcher/viewer. Владелец дополнительно указан в tree.owner_user_id.';
COMMENT ON COLUMN tree_member.role IS
    'Роль участия: tree_admin — управление деревом и составом, editor — правка данных, researcher — гипотезы и предложения, viewer — чтение.';

-- +goose Down
-- Откат ролей: снять новый CHECK, вернуть прежние значения и старый CHECK.
ALTER TABLE tree_member DROP CONSTRAINT tree_member_role_valid;

-- Роли researcher в старой схеме не было: при откате понижаем до viewer,
-- чтобы не выдать лишних прав (прежнее значение не восстановимо).
UPDATE tree_member SET role = 'viewer' WHERE role = 'researcher';

-- tree_admin сжимал owner и admin. Владельца восстанавливаем по
-- tree.owner_user_id — единственному достоверному признаку владения.
UPDATE tree_member AS m
SET role = 'owner'
FROM tree AS t
WHERE t.id = m.tree_id
  AND t.owner_user_id = m.user_id
  AND m.role = 'tree_admin';

UPDATE tree_member SET role = 'admin' WHERE role = 'tree_admin';

ALTER TABLE tree_member
    ADD CONSTRAINT tree_member_role_valid
    CHECK (role IN ('owner', 'admin', 'editor', 'viewer'));

COMMENT ON TABLE tree_member IS
    'Участие пользователя в дереве. Владелец дополнительно указан в tree.owner_user_id; роли временные до решения OD-01.';
COMMENT ON COLUMN tree_member.role IS NULL;

DROP TABLE IF EXISTS security_audit_event;
DROP TABLE IF EXISTS tree_invitation;
