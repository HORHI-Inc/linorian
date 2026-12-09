-- +goose Up
-- Research, шаг 4: индексы поиска и обратных связей.
--
-- pg_trgm уже создан в 00006 вместе с поиском по именам персон; здесь
-- расширение не дублируется, используются его gin_trgm_ops. GIN-индексы
-- ускоряют ILIKE '%...%' по названию источника, цитате и названию места:
-- это поиск исследователя, а не полнотекстовый поиск с морфологией.
--
-- Остальные индексы закрывают частые выборки: доказательства по цитате,
-- все привязки медиа к объекту (например, портреты персоны) и дочерние
-- места дерева для карты и иерархии.

CREATE INDEX source_title_trgm_idx
    ON source USING gin (title gin_trgm_ops);
CREATE INDEX citation_quote_trgm_idx
    ON citation USING gin (quote gin_trgm_ops);
CREATE INDEX place_name_name_trgm_idx
    ON place_name USING gin (name gin_trgm_ops);

-- Обратный поиск: какие утверждения опираются на цитату (важно при
-- редактировании и удалении источника).
CREATE INDEX assertion_evidence_citation_id_idx
    ON assertion_evidence (citation_id);

-- Обратный поиск: какие медиа привязаны к персоне/событию/месту.
CREATE INDEX media_link_target_type_target_id_idx
    ON media_link (target_type, target_id);

-- Дочерние места дерева и выборка мест с координатами для карты.
CREATE INDEX place_tree_id_parent_id_idx
    ON place (tree_id, parent_id);

-- +goose Down
DROP INDEX IF EXISTS place_tree_id_parent_id_idx;
DROP INDEX IF EXISTS media_link_target_type_target_id_idx;
DROP INDEX IF EXISTS assertion_evidence_citation_id_idx;
DROP INDEX IF EXISTS place_name_name_trgm_idx;
DROP INDEX IF EXISTS citation_quote_trgm_idx;
DROP INDEX IF EXISTS source_title_trgm_idx;
