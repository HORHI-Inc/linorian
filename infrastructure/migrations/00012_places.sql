-- +goose Up
-- Research, шаг 3: справочник мест и связь событий/архивов с местами.
--
-- place — постоянный внутренний идентификатор места, а не строка названия:
-- у населённого пункта за века менялись имя, язык и административная
-- принадлежность. Названия живут в place_name с языком, транслитерацией,
-- периодом применимости и признаком предпочтительного. Иерархия
-- страна → регион → район → город/село — parent_id; удаление места
-- с дочерними запрещено (ON DELETE RESTRICT), обычный путь — deleted_at.
--
-- Координаты необязательны, но если заданы — проверяются CHECK: широта
-- −90…90, долгота −180…180. Источник координат и лицензия фиксируются
-- отдельно (Wikidata CC0, OSM ODbL): карта не должна показывать данные
-- без указания происхождения.
--
-- genealogy_event.place_text остаётся: историческая запись может не иметь
-- нормализованного места. Новая колонка place_id ссылается на справочник
-- и обнуляется при удалении места, не унося событие.
--
-- repository.place_id из 00010 получает внешний ключ здесь, когда таблица
-- place уже существует.

CREATE TABLE place (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    parent_id uuid REFERENCES place(id) ON DELETE RESTRICT,
    kind text NOT NULL DEFAULT 'other',
    latitude double precision,
    longitude double precision,
    coord_source text,
    license text NOT NULL DEFAULT '',
    notes text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    CONSTRAINT place_kind_valid
        CHECK (kind IN ('country', 'region', 'district', 'city', 'town',
                        'village', 'church', 'cemetery', 'estate', 'other')),
    CONSTRAINT place_latitude_valid
        CHECK (latitude IS NULL OR latitude BETWEEN -90 AND 90),
    CONSTRAINT place_longitude_valid
        CHECK (longitude IS NULL OR longitude BETWEEN -180 AND 180),
    CONSTRAINT place_coord_source_valid
        CHECK (coord_source IS NULL OR coord_source IN ('manual', 'wikidata', 'osm', 'other')),
    CONSTRAINT place_parent_not_self
        CHECK (parent_id IS NULL OR parent_id <> id)
);

CREATE TRIGGER place_set_updated_at
    BEFORE UPDATE ON place
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE place IS
    'Место дерева: постоянный идентификатор, иерархия, координаты, источник координат и лицензия. Названия — в place_name.';
COMMENT ON COLUMN place.tree_id IS
    'Дерево места; при удалении дерева места удаляются каскадом.';
COMMENT ON COLUMN place.parent_id IS
    'Вышестоящее место (страна → регион → район → город); NULL — верхний уровень. Удаление с дочерними местами запрещено.';
COMMENT ON COLUMN place.kind IS
    'Тип места: country, region, district, city, town, village, church, cemetery, estate или other.';
COMMENT ON COLUMN place.latitude IS
    'Широта в градусах, −90…90; NULL — координаты не заданы.';
COMMENT ON COLUMN place.longitude IS
    'Долгота в градусах, −180…180; NULL — координаты не заданы.';
COMMENT ON COLUMN place.coord_source IS
    'Источник координат: manual, wikidata, osm или other; NULL — координаты не заданы.';
COMMENT ON COLUMN place.license IS
    'Лицензия данных места (например, CC0 для Wikidata, ODbL для OSM); пусто — не указана.';
COMMENT ON COLUMN place.notes IS
    'Заметки о месте и его идентификации.';
COMMENT ON COLUMN place.deleted_at IS
    'Мягкое удаление: строка остаётся в базе и истории, но скрыта из API.';

CREATE TABLE place_name (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    place_id uuid NOT NULL REFERENCES place(id) ON DELETE CASCADE,
    name text NOT NULL,
    language text NOT NULL DEFAULT '',
    transliteration text NOT NULL DEFAULT '',
    period_start integer,
    period_end integer,
    is_preferred boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT place_name_period_valid
        CHECK (period_start IS NULL OR period_end IS NULL OR period_start <= period_end)
);

-- Названия места по языкам и периодам; обратный поиск места по названию
-- даёт GIN-индекс в 00013.
CREATE INDEX place_name_place_id_idx ON place_name (place_id);
CREATE INDEX place_name_tree_id_idx ON place_name (tree_id);

CREATE TRIGGER place_name_set_updated_at
    BEFORE UPDATE ON place_name
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE place_name IS
    'Историческое или языковое название места: язык, транслитерация, период применимости и признак предпочтительного.';
COMMENT ON COLUMN place_name.tree_id IS
    'Дерево названия; дублирует place.tree_id для запросов в границах дерева.';
COMMENT ON COLUMN place_name.place_id IS
    'Место; при удалении места названия удаляются каскадом.';
COMMENT ON COLUMN place_name.name IS
    'Название места в исходной форме; обязательно и используется в поиске.';
COMMENT ON COLUMN place_name.language IS
    'Язык названия (код или метка); пусто — не указан.';
COMMENT ON COLUMN place_name.transliteration IS
    'Транслитерация названия латиницей; пусто — не указана.';
COMMENT ON COLUMN place_name.period_start IS
    'Первый год применимости названия; NULL — начало неизвестно.';
COMMENT ON COLUMN place_name.period_end IS
    'Последний год применимости названия; NULL — конец неизвестен.';
COMMENT ON COLUMN place_name.is_preferred IS
    'Предпочтительное название для показа; у места может быть не более одного, это проверяет сервис.';

ALTER TABLE genealogy_event
    ADD COLUMN place_id uuid REFERENCES place(id) ON DELETE SET NULL;

COMMENT ON COLUMN genealogy_event.place_id IS
    'Нормализованное место события (place); NULL — место не указано. При удалении места обнуляется, place_text сохраняется.';

ALTER TABLE repository
    ADD CONSTRAINT repository_place_id_fkey
        FOREIGN KEY (place_id) REFERENCES place(id) ON DELETE SET NULL;

COMMENT ON COLUMN repository.place_id IS
    'Место хранения (place); NULL — не указано. При удалении места ссылка обнуляется.';

-- +goose Down
-- Порядок обратный накату: сначала снимаем внешние ключи на place, затем
-- удаляем справочник. Колонка genealogy_event.place_id уходит вместе со
-- своим FK; place_text и сами события остаются на месте.
ALTER TABLE repository DROP CONSTRAINT IF EXISTS repository_place_id_fkey;
ALTER TABLE genealogy_event DROP COLUMN IF EXISTS place_id;

DROP TABLE IF EXISTS place_name;
DROP TABLE IF EXISTS place;
