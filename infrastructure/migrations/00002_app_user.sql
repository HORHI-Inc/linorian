-- +goose Up
-- Учётная запись пользователя: минимум для участия в деревьях.
-- Аутентификация (сессии, MFA, внешние провайдеры) появится отдельными
-- задачами; здесь достаточно идентичности и признака администратора установки.
CREATE TABLE app_user (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email text NOT NULL,
    display_name text NOT NULL DEFAULT '',
    password_hash text,
    is_platform_admin boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT app_user_email_not_blank CHECK (btrim(email) <> '')
);

-- Email сравнивается без учёта регистра: одна учётная запись на адрес.
CREATE UNIQUE INDEX app_user_email_lower_uidx ON app_user (lower(email));

CREATE TRIGGER app_user_set_updated_at
    BEFORE UPDATE ON app_user
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE app_user IS
    'Учётные записи LINORIAN. Пароль хранится только хэшем; пусто — вход через внешний провайдер.';
COMMENT ON COLUMN app_user.is_platform_admin IS
    'Администратор установки (OD-01); не даёт прав на чужие деревья автоматически.';

-- +goose Down
DROP TABLE IF EXISTS app_user;
