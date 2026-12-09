-- +goose Up
-- Research, шаг 2: медиаобъекты и их привязки к сущностям дерева.
--
-- Оригинал файла неизменяем: в media_object хранится описание и место
-- в хранилище (storage_key), а сам файл лежит на локальном томе за Storage
-- Adapter. SHA-256 считается при загрузке и служит контрольной суммой;
-- повторная загрузка того же файла в дерево определяется по (tree_id, sha256)
-- и не создаёт второй объект. Формат суммы проверяется CHECK: 64 шестнадцате-
-- ричных символа в нижнем регистре.
--
-- Производные файлы (миниатюры, реставрация, колоризация) — отдельные
-- записи media_object со своим storage_key, а не замена оригинала.
--
-- media_link — привязка медиа к персоне, событию, союзу, источнику, цитате
-- или месту. Цель полиморфна (target_type/target_id), поэтому внешнего ключа
-- на неё нет; целостность и принадлежность дереву проверяет сервис.
-- Первичный ключ (media_id, target_type, target_id, role) не даёт
-- продублировать одну и ту же роль привязки.
--
-- Удаление источника обнуляет media_object.source_id: скан переживает
-- удаление библиографической записи. uploaded_by без внешнего ключа —
-- по тому же принципу, что автор утверждения: объект и его история важнее
-- учётной записи загрузившего.

CREATE TABLE media_object (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    kind text NOT NULL DEFAULT 'other',
    storage_key text NOT NULL,
    original_name text NOT NULL DEFAULT '',
    mime text NOT NULL DEFAULT '',
    size_bytes bigint NOT NULL DEFAULT 0,
    sha256 char(64) NOT NULL,
    width integer,
    height integer,
    caption text NOT NULL DEFAULT '',
    source_id uuid REFERENCES source(id) ON DELETE SET NULL,
    uploaded_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    CONSTRAINT media_object_kind_valid
        CHECK (kind IN ('document', 'photo', 'audio', 'video', 'other')),
    CONSTRAINT media_object_storage_key_unique UNIQUE (storage_key),
    CONSTRAINT media_object_tree_id_sha256_unique UNIQUE (tree_id, sha256),
    CONSTRAINT media_object_sha256_format
        CHECK (sha256 ~ '^[0-9a-f]{64}$')
);

-- Галерея дерева (без мягко удалённых) и привязанные к источнику документы.
CREATE INDEX media_object_tree_id_deleted_at_idx
    ON media_object (tree_id, deleted_at);
CREATE INDEX media_object_source_id_idx ON media_object (source_id);

CREATE TRIGGER media_object_set_updated_at
    BEFORE UPDATE ON media_object
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE media_object IS
    'Медиаобъект дерева: скан, фотография, аудио или видео. Оригинал неизменяем, SHA-256 — контрольная сумма, файл — за Storage Adapter.';
COMMENT ON COLUMN media_object.tree_id IS
    'Дерево медиаобъекта; при удалении дерева объекты удаляются каскадом.';
COMMENT ON COLUMN media_object.kind IS
    'Тип медиа: document, photo, audio, video или other.';
COMMENT ON COLUMN media_object.storage_key IS
    'Ключ объекта в хранилище (относительный путь или ключ S3-совместимого адаптера); уникален.';
COMMENT ON COLUMN media_object.original_name IS
    'Имя загруженного файла для показа пользователю; не используется как путь в хранилище.';
COMMENT ON COLUMN media_object.mime IS
    'MIME-тип файла; пусто — не определён.';
COMMENT ON COLUMN media_object.size_bytes IS
    'Размер файла в байтах; 0 — размер не указан.';
COMMENT ON COLUMN media_object.sha256 IS
    'SHA-256 файла, 64 шестнадцатеричных символа в нижнем регистре. Вместе с tree_id не даёт загрузить дубликат.';
COMMENT ON COLUMN media_object.width IS
    'Ширина изображения или видео в пикселях; NULL — неприменимо или неизвестна.';
COMMENT ON COLUMN media_object.height IS
    'Высота изображения или видео в пикселях; NULL — неприменимо или неизвестна.';
COMMENT ON COLUMN media_object.caption IS
    'Подпись к медиаобъекту; пусто — подписи нет.';
COMMENT ON COLUMN media_object.source_id IS
    'Источник, к которому относится скан; NULL — источник не указан. При удалении источника обнуляется.';
COMMENT ON COLUMN media_object.uploaded_by IS
    'Пользователь, загрузивший файл; NULL — загрузчик неизвестен. Внешнего ключа нет: объект переживает удаление аккаунта.';
COMMENT ON COLUMN media_object.deleted_at IS
    'Мягкое удаление: строка остаётся в базе и истории, но скрыта из API; файл удаляет сервис хранилища.';

CREATE TABLE media_link (
    media_id uuid NOT NULL REFERENCES media_object(id) ON DELETE CASCADE,
    target_type text NOT NULL,
    target_id uuid NOT NULL,
    role text NOT NULL DEFAULT 'other',
    position integer NOT NULL DEFAULT 0,
    PRIMARY KEY (media_id, target_type, target_id, role),
    CONSTRAINT media_link_target_type_valid
        CHECK (target_type IN ('person', 'event', 'union', 'source', 'citation', 'place')),
    CONSTRAINT media_link_role_valid
        CHECK (role IN ('portrait', 'document', 'illustration', 'other'))
);

COMMENT ON TABLE media_link IS
    'Привязка медиаобъекта к персоне, событию, союзу, источнику, цитате или месту с ролью. Цель полиморфна, целостность проверяет сервис.';
COMMENT ON COLUMN media_link.media_id IS
    'Медиаобъект; при его удалении привязки удаляются каскадом.';
COMMENT ON COLUMN media_link.target_type IS
    'Тип цели: person, event, union, source, citation или place.';
COMMENT ON COLUMN media_link.target_id IS
    'Идентификатор цели; принадлежность дереву проверяет сервис.';
COMMENT ON COLUMN media_link.role IS
    'Роль медиа при цели: portrait (портрет), document (документ), illustration (иллюстрация) или other.';
COMMENT ON COLUMN media_link.position IS
    'Порядок привязки для стабильного показа; по умолчанию 0.';

-- +goose Down
DROP TABLE IF EXISTS media_link;
DROP TABLE IF EXISTS media_object;
