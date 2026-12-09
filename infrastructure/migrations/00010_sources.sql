-- +goose Up
-- Research, шаг 1: архивы, источники, цитаты, утверждения и доказательства.
--
-- Архивная иерархия «архив → фонд → опись → дело» хранится в одной таблице
-- repository: каждый уровень — строка с parent_id на вышестоящую единицу,
-- а kind называет уровень. ON DELETE RESTRICT у parent_id не даёт удалить
-- архив вместе с фондами, пока иерархия не разобрана; обычный путь — мягкое
-- удаление через deleted_at.
--
-- Источник (source) — библиографическое описание документа, книги, записи
-- или сайта. Удаление архива не уносит источник: repository_id обнуляется,
-- потому что описание документа сохраняет ценность и без учреждения.
--
-- Цитата (citation) — точная ссылка внутри источника: страница, лист,
-- фрагмент скана (координаты в jsonb) и интерпретация исследователя.
-- Утверждение (assertion) — то, что мы утверждаем о персоне, событии, союзе
-- или месте; value хранится в jsonb, статус достоверности — отдельным полем
-- из фиксированного набора. Доказательство (assertion_evidence) связывает
-- утверждение с цитатой и направлением supports/refutes: у одного
-- утверждения одновременно могут быть и поддерживающие, и опровергающие
-- свидетельства.
--
-- subject_type/subject_id утверждения полиморфны (person/event/union/place),
-- поэтому внешнего ключа на субъект нет — целостность проверяет сервис.
-- author_user_id тоже без внешнего ключа: утверждение переживает удаление
-- аккаунта, как revision и security_audit_event.
--
-- repository.place_id — место хранения (город, архив). Внешний ключ на place
-- добавляется в 00012, после создания справочника мест; здесь только колонка.

CREATE TABLE repository (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    parent_id uuid REFERENCES repository(id) ON DELETE RESTRICT,
    kind text NOT NULL DEFAULT 'other',
    name text NOT NULL,
    reference_code text NOT NULL DEFAULT '',
    place_id uuid,
    notes text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    CONSTRAINT repository_kind_valid
        CHECK (kind IN ('archive', 'fond', 'opis', 'delo',
                        'library', 'registry', 'museum', 'website', 'other')),
    CONSTRAINT repository_parent_not_self
        CHECK (parent_id IS NULL OR parent_id <> id)
);

-- Архивы дерева и дочерние единицы хранения выбранного уровня.
CREATE INDEX repository_tree_id_idx ON repository (tree_id);
CREATE INDEX repository_parent_id_idx ON repository (parent_id);

CREATE TRIGGER repository_set_updated_at
    BEFORE UPDATE ON repository
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE repository IS
    'Единица архивного хранения: архив, фонд, опись, дело, библиотека, музей, сайт. Иерархия — parent_id.';
COMMENT ON COLUMN repository.tree_id IS
    'Дерево единицы хранения; при удалении дерева иерархия удаляется каскадом.';
COMMENT ON COLUMN repository.parent_id IS
    'Вышестоящая единица хранения (архив → фонд → опись → дело); NULL — верхний уровень. Удаление с дочерними единицами запрещено.';
COMMENT ON COLUMN repository.kind IS
    'Уровень или тип: archive, fond, opis, delo, library, registry, museum, website или other.';
COMMENT ON COLUMN repository.name IS
    'Название учреждения или единицы хранения.';
COMMENT ON COLUMN repository.reference_code IS
    'Точный шифр хранения (номер фонда, описи, дела); пусто — шифр не задан.';
COMMENT ON COLUMN repository.place_id IS
    'Место хранения (place); NULL — не указано. Внешний ключ добавляется в 00012 после создания справочника мест.';
COMMENT ON COLUMN repository.notes IS
    'Заметки об учреждении или единице хранения.';
COMMENT ON COLUMN repository.deleted_at IS
    'Мягкое удаление: строка остаётся в базе и истории, но скрыта из API.';

CREATE TABLE source (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    repository_id uuid REFERENCES repository(id) ON DELETE SET NULL,
    kind text NOT NULL DEFAULT 'other',
    title text NOT NULL,
    author text NOT NULL DEFAULT '',
    publication text NOT NULL DEFAULT '',
    year integer,
    url text NOT NULL DEFAULT '',
    archive_reference text NOT NULL DEFAULT '',
    license text NOT NULL DEFAULT '',
    access_terms text NOT NULL DEFAULT '',
    notes text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    CONSTRAINT source_kind_valid
        CHECK (kind IN ('document', 'book', 'article', 'website',
                        'interview', 'record', 'photograph', 'other'))
);

-- Источники дерева и источники выбранной единицы хранения.
CREATE INDEX source_tree_id_idx ON source (tree_id);
CREATE INDEX source_tree_id_deleted_at_idx ON source (tree_id, deleted_at);
CREATE INDEX source_repository_id_idx ON source (repository_id);

CREATE TRIGGER source_set_updated_at
    BEFORE UPDATE ON source
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE source IS
    'Библиографическое описание источника: документ, книга, статья, сайт, интервью, запись, фотография.';
COMMENT ON COLUMN source.repository_id IS
    'Единица архивного хранения, к которой относится источник; NULL — источник вне архива. При удалении архива обнуляется.';
COMMENT ON COLUMN source.kind IS
    'Тип источника: document, book, article, website, interview, record, photograph или other.';
COMMENT ON COLUMN source.title IS
    'Название источника; обязательно и используется в поиске.';
COMMENT ON COLUMN source.author IS
    'Автор или составитель; пусто — не указан.';
COMMENT ON COLUMN source.publication IS
    'Издание, сборник или публикация, где напечатан источник; пусто — не указано.';
COMMENT ON COLUMN source.year IS
    'Год публикации или создания; NULL — неизвестен.';
COMMENT ON COLUMN source.url IS
    'Адрес источника в сети; пусто — источника в сети нет.';
COMMENT ON COLUMN source.archive_reference IS
    'Архивная ссылка в текстовом виде (шифр, номер листа); пусто — не указана.';
COMMENT ON COLUMN source.license IS
    'Лицензия или правовой режим использования; пусто — не указан.';
COMMENT ON COLUMN source.access_terms IS
    'Условия доступа к источнику; пусто — не заданы.';
COMMENT ON COLUMN source.notes IS
    'Заметки об источнике.';
COMMENT ON COLUMN source.deleted_at IS
    'Мягкое удаление: строка остаётся в базе и истории, но скрыта из API.';

CREATE TABLE citation (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    source_id uuid NOT NULL REFERENCES source(id) ON DELETE CASCADE,
    page text NOT NULL DEFAULT '',
    sheet text NOT NULL DEFAULT '',
    quote text NOT NULL DEFAULT '',
    interpretation text NOT NULL DEFAULT '',
    fragment jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);

-- Цитаты источника (основной запрос карточки источника).
CREATE INDEX citation_source_id_idx ON citation (source_id);
CREATE INDEX citation_tree_id_idx ON citation (tree_id);

CREATE TRIGGER citation_set_updated_at
    BEFORE UPDATE ON citation
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE citation IS
    'Точная ссылка внутри источника: страница, лист, цитата, фрагмент скана и интерпретация исследователя.';
COMMENT ON COLUMN citation.source_id IS
    'Источник цитаты; при удалении источника цитата удаляется каскадом.';
COMMENT ON COLUMN citation.page IS
    'Страница источника; пусто — не указана.';
COMMENT ON COLUMN citation.sheet IS
    'Лист или лист-оборот архивного дела; пусто — не указан.';
COMMENT ON COLUMN citation.quote IS
    'Прямая цитата из источника; пусто — цитата не выделена. Используется в поиске.';
COMMENT ON COLUMN citation.interpretation IS
    'Интерпретация цитаты исследователем: что из неё следует и с какой осторожностью.';
COMMENT ON COLUMN citation.fragment IS
    'Координаты фрагмента на скане (jsonb); NULL — фрагмент не выделен.';
COMMENT ON COLUMN citation.deleted_at IS
    'Мягкое удаление: строка остаётся в базе и истории, но скрыта из API.';

CREATE TABLE assertion (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tree_id uuid NOT NULL REFERENCES tree(id) ON DELETE CASCADE,
    subject_type text NOT NULL,
    subject_id uuid NOT NULL,
    predicate text NOT NULL,
    value jsonb NOT NULL,
    display_text text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'unverified',
    author_user_id uuid,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    CONSTRAINT assertion_subject_type_valid
        CHECK (subject_type IN ('person', 'event', 'union', 'place')),
    CONSTRAINT assertion_predicate_valid
        CHECK (predicate IN ('name', 'birth', 'death', 'sex', 'parent', 'partner',
                             'event', 'residence', 'occupation', 'religion',
                             'education', 'military', 'property', 'burial', 'other')),
    CONSTRAINT assertion_status_valid
        CHECK (status IN ('unverified', 'hypothesis', 'probable',
                          'confirmed', 'disputed', 'refuted'))
);

-- Утверждения о конкретном субъекте (карточка персоны/события/места)
-- и срез по статусу достоверности внутри дерева.
CREATE INDEX assertion_tree_id_subject_idx
    ON assertion (tree_id, subject_type, subject_id);
CREATE INDEX assertion_tree_id_status_idx ON assertion (tree_id, status);

CREATE TRIGGER assertion_set_updated_at
    BEFORE UPDATE ON assertion
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE assertion IS
    'Утверждение о персоне, событии, союзе или месте: предикат, значение, статус достоверности, автор и версия.';
COMMENT ON COLUMN assertion.subject_type IS
    'Тип субъекта утверждения: person, event, union или place. Внешнего ключа нет — субъект полиморфен.';
COMMENT ON COLUMN assertion.subject_id IS
    'Идентификатор субъекта; принадлежность дереву проверяет сервис.';
COMMENT ON COLUMN assertion.predicate IS
    'Предикат утверждения: name, birth, death, sex, parent, partner, event, residence, occupation, religion, education, military, property, burial или other.';
COMMENT ON COLUMN assertion.value IS
    'Значение утверждения в JSON; структура зависит от предиката.';
COMMENT ON COLUMN assertion.display_text IS
    'Готовая строка для показа утверждения; пусто — собирается приложением из value.';
COMMENT ON COLUMN assertion.status IS
    'Статус достоверности: unverified, hypothesis, probable, confirmed, disputed или refuted. Единой вероятности истинности нет.';
COMMENT ON COLUMN assertion.author_user_id IS
    'Автор утверждения; NULL — автор не указан. Внешнего ключа нет: утверждение переживает удаление аккаунта.';
COMMENT ON COLUMN assertion.version IS
    'Версия строки для оптимистичной блокировки: растёт при каждой правке.';
COMMENT ON COLUMN assertion.deleted_at IS
    'Мягкое удаление: строка остаётся в базе и истории, но скрыта из API.';

CREATE TABLE assertion_evidence (
    assertion_id uuid NOT NULL REFERENCES assertion(id) ON DELETE CASCADE,
    citation_id uuid NOT NULL REFERENCES citation(id) ON DELETE CASCADE,
    direction text NOT NULL,
    note text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (assertion_id, citation_id, direction),
    CONSTRAINT assertion_evidence_direction_valid
        CHECK (direction IN ('supports', 'refutes'))
);

COMMENT ON TABLE assertion_evidence IS
    'Доказательство утверждения: цитата и направление supports/refutes. Первичный ключ не даёт продублировать одну и ту же связь.';
COMMENT ON COLUMN assertion_evidence.assertion_id IS
    'Утверждение; при удалении утверждения доказательства удаляются каскадом.';
COMMENT ON COLUMN assertion_evidence.citation_id IS
    'Цитата-доказательство; при удалении цитаты связь удаляется каскадом.';
COMMENT ON COLUMN assertion_evidence.direction IS
    'Направление: supports — поддерживает, refutes — опровергает. У утверждения могут быть оба направления одновременно.';
COMMENT ON COLUMN assertion_evidence.note IS
    'Пояснение, что именно подтверждает или опровергает цитата; пусто — пояснения нет.';

-- +goose Down
DROP TABLE IF EXISTS assertion_evidence;
DROP TABLE IF EXISTS assertion;
DROP TABLE IF EXISTS citation;
DROP TABLE IF EXISTS source;
DROP TABLE IF EXISTS repository;
