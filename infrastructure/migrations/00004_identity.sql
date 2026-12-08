-- +goose Up
-- Сессии входа. Токен живёт в cookie клиента, в базе хранится только его
-- хэш: утечка таблицы не даёт готовых учётных данных.

CREATE TABLE session (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    token_hash bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    user_agent text NOT NULL DEFAULT '',
    ip_hash text NOT NULL DEFAULT '',
    CONSTRAINT session_token_hash_unique UNIQUE (token_hash)
);

-- Сессии пользователя: список активных устройств и массовый отзыв.
CREATE INDEX session_user_id_idx ON session (user_id);
-- Чистка истёкших сессий: задача ищет по сроку, а не сканирует таблицу.
CREATE INDEX session_expires_at_idx ON session (expires_at);

COMMENT ON TABLE session IS
    'Сессии входа LINORIAN: срок, отзыв и метаданные устройства. В базе хранится только хэш токена.';
COMMENT ON COLUMN session.token_hash IS
    'SHA-256 токена сессии (32 случайных байта base64url); сам токен есть только у клиента. В базе только хэш.';
COMMENT ON COLUMN session.expires_at IS
    'Момент истечения сессии: после него токен не принимается, строка живёт до чистки.';
COMMENT ON COLUMN session.revoked_at IS
    'Момент отзыва (выход, смена пароля); NULL — сессия действует.';
COMMENT ON COLUMN session.user_agent IS
    'User-Agent на момент входа: показывается в списке активных сессий.';
COMMENT ON COLUMN session.ip_hash IS
    'Хэш IP-адреса на момент входа; открытый адрес не хранится.';

-- +goose Down
DROP TABLE IF EXISTS session;
