-- LINORIAN: черновик схемы PostgreSQL
-- Статус: архитектурный каркас; до production уточняется миграциями и тестами.
-- Приватные семейные данные в этом файле отсутствуют.

CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS postgis;

CREATE TYPE tree_privacy AS ENUM ('private', 'members', 'public_deceased_only');
CREATE TYPE tree_role AS ENUM ('tree_admin', 'editor', 'researcher', 'viewer');
CREATE TYPE living_state AS ENUM ('living', 'deceased', 'unknown');
CREATE TYPE research_level AS ENUM ('L1', 'L2', 'L3');
CREATE TYPE date_precision AS ENUM ('day', 'month', 'year', 'decade', 'interval', 'unknown');
CREATE TYPE date_qualifier AS ENUM ('exact', 'about', 'before', 'after', 'between', 'from_to', 'estimated', 'unknown');
CREATE TYPE assertion_status AS ENUM ('unreviewed', 'hypothesis', 'probable', 'supported', 'verified', 'disputed', 'refuted');
CREATE TYPE union_kind AS ENUM ('marriage', 'civil_union', 'partnership', 'cohabitation', 'relationship', 'unknown');
CREATE TYPE parent_child_kind AS ENUM ('biological', 'adoptive', 'step', 'foster', 'guardian', 'donor_surrogacy', 'social', 'unknown', 'custom');
CREATE TYPE evidence_role AS ENUM ('supports', 'contradicts', 'mentions', 'contextualizes');
CREATE TYPE media_kind AS ENUM ('person_photo', 'document_scan', 'audio', 'video', 'other');
CREATE TYPE consent_purpose AS ENUM ('store_personal_data', 'share_with_members', 'public_deceased_profile', 'face_matching', 'cloud_ai', 'audio_recording', 'audio_transcription', 'social_import', 'image_derivative');

CREATE TABLE app_user (
  user_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email text UNIQUE,
  username text UNIQUE,
  password_hash text,
  display_name text NOT NULL,
  locale text NOT NULL DEFAULT 'ru',
  timezone text NOT NULL DEFAULT 'Europe/Helsinki',
  mfa_enabled boolean NOT NULL DEFAULT false,
  status text NOT NULL DEFAULT 'active',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE tree (
  tree_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL,
  owner_user_id uuid NOT NULL REFERENCES app_user(user_id),
  privacy tree_privacy NOT NULL DEFAULT 'private',
  publication_enabled boolean NOT NULL DEFAULT false,
  default_locale text NOT NULL DEFAULT 'ru',
  timezone text NOT NULL DEFAULT 'Europe/Helsinki',
  people_quota integer NOT NULL DEFAULT 99000 CHECK (people_quota > 0),
  storage_quota_bytes bigint NOT NULL DEFAULT 5368709120 CHECK (storage_quota_bytes >= 0),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  version bigint NOT NULL DEFAULT 1
);

CREATE TABLE tree_member (
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES app_user(user_id) ON DELETE CASCADE,
  role tree_role NOT NULL,
  membership_status text NOT NULL DEFAULT 'invited' CHECK (membership_status IN ('invited','active','suspended','revoked')),
  invited_by uuid REFERENCES app_user(user_id),
  joined_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tree_id, user_id)
);
CREATE INDEX ix_tree_member_user ON tree_member(user_id, membership_status);

CREATE TABLE person (
  person_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  sex_code text NOT NULL DEFAULT 'U' CHECK (sex_code IN ('M','F','X','U')),
  living_status living_state NOT NULL DEFAULT 'unknown',
  research_level research_level NOT NULL DEFAULT 'L1',
  visibility text NOT NULL DEFAULT 'tree_members' CHECK (visibility IN ('private','tree_admins','tree_members','public_deceased_only')),
  preferred_display_name text,
  notes text,
  version bigint NOT NULL DEFAULT 1,
  created_by uuid REFERENCES app_user(user_id),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tree_id, person_id)
);
CREATE INDEX ix_person_tree ON person(tree_id, person_id);

CREATE TABLE person_name (
  person_name_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL,
  person_id uuid NOT NULL,
  name_type text NOT NULL DEFAULT 'preferred',
  full_text text NOT NULL,
  given_names text,
  surname text,
  patronymic text,
  prefix text,
  suffix text,
  language_code text,
  script_code text,
  is_preferred boolean NOT NULL DEFAULT false,
  raw_source_text text,
  created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tree_id, person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE
);
CREATE INDEX ix_person_name_trgm ON person_name USING gin (full_text gin_trgm_ops);
CREATE INDEX ix_person_name_tree ON person_name(tree_id, person_id);

CREATE TABLE date_expression (
  date_expression_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  raw_text text NOT NULL,
  calendar_code text NOT NULL DEFAULT 'unknown',
  precision date_precision NOT NULL DEFAULT 'unknown',
  qualifier date_qualifier NOT NULL DEFAULT 'unknown',
  earliest_date date,
  latest_date date,
  original_style text,
  jurisdiction_code text,
  conversion_rule_id text,
  conversion_status text NOT NULL DEFAULT 'unresolved',
  normalization_note text,
  CHECK (earliest_date IS NULL OR latest_date IS NULL OR earliest_date <= latest_date)
);

CREATE TABLE place (
  place_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  place_type text NOT NULL DEFAULT 'settlement',
  geom geometry(Point, 4326),
  external_ids jsonb NOT NULL DEFAULT '{}'::jsonb,
  source_license text,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE place_name (
  place_name_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  place_id uuid NOT NULL REFERENCES place(place_id) ON DELETE CASCADE,
  name text NOT NULL,
  language_code text,
  name_type text NOT NULL DEFAULT 'official',
  valid_from date,
  valid_to date,
  UNIQUE (place_id, name, name_type, valid_from)
);
CREATE INDEX ix_place_name_trgm ON place_name USING gin (name gin_trgm_ops);
CREATE TABLE place_relation (
  place_relation_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  parent_place_id uuid NOT NULL REFERENCES place(place_id),
  child_place_id uuid NOT NULL REFERENCES place(place_id),
  relation_type text NOT NULL,
  valid_from date,
  valid_to date,
  CHECK (parent_place_id <> child_place_id)
);

CREATE TABLE family_union (
  family_union_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  union_type union_kind NOT NULL DEFAULT 'unknown',
  status text NOT NULL DEFAULT 'unknown',
  start_date_id uuid REFERENCES date_expression(date_expression_id),
  end_date_id uuid REFERENCES date_expression(date_expression_id),
  place_id uuid REFERENCES place(place_id),
  notes text,
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tree_id, family_union_id)
);
CREATE TABLE family_partner (
  tree_id uuid NOT NULL,
  family_union_id uuid NOT NULL,
  person_id uuid NOT NULL,
  partner_role text NOT NULL DEFAULT 'partner',
  partner_order smallint NOT NULL DEFAULT 1,
  valid_from_date_id uuid REFERENCES date_expression(date_expression_id),
  valid_to_date_id uuid REFERENCES date_expression(date_expression_id),
  PRIMARY KEY (family_union_id, person_id),
  FOREIGN KEY (tree_id, family_union_id) REFERENCES family_union(tree_id, family_union_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE
);
CREATE INDEX ix_family_partner_person ON family_partner(tree_id, person_id);

CREATE TABLE parent_child_link (
  link_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL,
  parent_person_id uuid NOT NULL,
  child_person_id uuid NOT NULL,
  relation_kind parent_child_kind NOT NULL DEFAULT 'unknown',
  parent_role text NOT NULL DEFAULT 'unknown',
  is_genetic boolean,
  status assertion_status NOT NULL DEFAULT 'unreviewed',
  valid_from_date_id uuid REFERENCES date_expression(date_expression_id),
  notes text,
  created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tree_id, parent_person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, child_person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE,
  CHECK (parent_person_id <> child_person_id),
  UNIQUE (tree_id, parent_person_id, child_person_id, relation_kind)
);
CREATE INDEX ix_parent_child_parent ON parent_child_link(tree_id, parent_person_id);
CREATE INDEX ix_parent_child_child ON parent_child_link(tree_id, child_person_id);

CREATE TABLE genealogy_event (
  event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  event_type text NOT NULL,
  custom_type_id uuid,
  date_expression_id uuid REFERENCES date_expression(date_expression_id),
  place_id uuid REFERENCES place(place_id),
  description text,
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tree_id, event_id)
);
CREATE TABLE event_participant (
  tree_id uuid NOT NULL,
  event_id uuid NOT NULL,
  person_id uuid NOT NULL,
  participant_role text NOT NULL DEFAULT 'subject',
  PRIMARY KEY (event_id, person_id, participant_role),
  FOREIGN KEY (tree_id, event_id) REFERENCES genealogy_event(tree_id, event_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE
);

CREATE TABLE fact_assertion (
  assertion_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  subject_person_id uuid,
  subject_event_id uuid,
  predicate_code text NOT NULL,
  value_type text NOT NULL,
  value_text text,
  value_json jsonb,
  date_expression_id uuid REFERENCES date_expression(date_expression_id),
  place_id uuid REFERENCES place(place_id),
  status assertion_status NOT NULL DEFAULT 'unreviewed',
  rationale text,
  created_by uuid REFERENCES app_user(user_id),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK ((subject_person_id IS NOT NULL)::int + (subject_event_id IS NOT NULL)::int = 1),
  FOREIGN KEY (tree_id, subject_person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, subject_event_id) REFERENCES genealogy_event(tree_id, event_id) ON DELETE CASCADE,
  UNIQUE (tree_id, assertion_id)
);

CREATE TABLE source_record (
  source_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  source_kind text NOT NULL,
  title text NOT NULL,
  creator text,
  repository_name text,
  external_url text,
  publication_date text,
  rights_note text,
  metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tree_id, source_id)
);
CREATE TABLE archive_node (
  archive_node_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL,
  source_id uuid,
  parent_node_id uuid,
  node_type text NOT NULL CHECK (node_type IN ('archive','fond','inventory','file','page','fragment','other')),
  reference_code text,
  title text NOT NULL,
  valid_from text,
  valid_to text,
  metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
  FOREIGN KEY (tree_id, source_id) REFERENCES source_record(tree_id, source_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, parent_node_id) REFERENCES archive_node(tree_id, archive_node_id),
  UNIQUE (tree_id, archive_node_id)
);
CREATE TABLE citation (
  citation_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL,
  source_id uuid NOT NULL,
  archive_node_id uuid,
  locator text,
  quoted_text text,
  citation_text text,
  accessed_at timestamptz,
  FOREIGN KEY (tree_id, source_id) REFERENCES source_record(tree_id, source_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, archive_node_id) REFERENCES archive_node(tree_id, archive_node_id),
  UNIQUE (tree_id, citation_id)
);
CREATE TABLE evidence_link (
  evidence_link_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL,
  assertion_id uuid NOT NULL,
  citation_id uuid NOT NULL,
  evidence_role evidence_role NOT NULL,
  assessment text,
  notes text,
  FOREIGN KEY (tree_id, assertion_id) REFERENCES fact_assertion(tree_id, assertion_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, citation_id) REFERENCES citation(tree_id, citation_id) ON DELETE CASCADE,
  UNIQUE (assertion_id, citation_id, evidence_role)
);

CREATE TABLE catalog_type (
  catalog_type_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code text NOT NULL UNIQUE,
  label text NOT NULL,
  schema_definition jsonb NOT NULL DEFAULT '{}'::jsonb,
  administrator_managed boolean NOT NULL DEFAULT true
);
CREATE TABLE catalog_item (
  catalog_item_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  catalog_type_id uuid NOT NULL REFERENCES catalog_type(catalog_type_id),
  scope_tree_id uuid REFERENCES tree(tree_id) ON DELETE CASCADE,
  canonical_label text NOT NULL,
  valid_from date,
  valid_to date,
  attributes jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE catalog_item_name (
  catalog_item_name_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  catalog_item_id uuid NOT NULL REFERENCES catalog_item(catalog_item_id) ON DELETE CASCADE,
  name text NOT NULL,
  language_code text,
  name_type text NOT NULL DEFAULT 'alias',
  valid_from date,
  valid_to date
);
CREATE TABLE catalog_item_relation (
  catalog_item_relation_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  from_item_id uuid NOT NULL REFERENCES catalog_item(catalog_item_id) ON DELETE CASCADE,
  to_item_id uuid NOT NULL REFERENCES catalog_item(catalog_item_id) ON DELETE CASCADE,
  relation_type text NOT NULL,
  valid_from date,
  valid_to date,
  CHECK (from_item_id <> to_item_id)
);

CREATE TABLE storage_provider (
  storage_provider_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  provider_code text NOT NULL,
  display_name text NOT NULL,
  enabled boolean NOT NULL DEFAULT false,
  configuration jsonb NOT NULL DEFAULT '{}'::jsonb,
  secret_reference text,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE media_asset (
  media_asset_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  storage_provider_id uuid REFERENCES storage_provider(storage_provider_id),
  media_kind media_kind NOT NULL,
  object_key text,
  external_asset_id text,
  original_filename text,
  mime_type text,
  size_bytes bigint,
  sha256 char(64),
  privacy_level text NOT NULL DEFAULT 'tree_members',
  rights_note text,
  derivative_of uuid,
  metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tree_id, media_asset_id),
  FOREIGN KEY (tree_id, derivative_of) REFERENCES media_asset(tree_id, media_asset_id)
);
CREATE TABLE person_media_link (
  tree_id uuid NOT NULL,
  person_id uuid NOT NULL,
  media_asset_id uuid NOT NULL,
  media_role text NOT NULL DEFAULT 'associated',
  sort_order integer NOT NULL DEFAULT 0,
  PRIMARY KEY (person_id, media_asset_id, media_role),
  FOREIGN KEY (tree_id, person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, media_asset_id) REFERENCES media_asset(tree_id, media_asset_id) ON DELETE CASCADE
);
CREATE TABLE media_face_match (
  face_match_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL,
  media_asset_id uuid NOT NULL,
  person_id uuid NOT NULL,
  provider_code text NOT NULL,
  external_face_id text,
  confidence numeric(5,4) CHECK (confidence IS NULL OR (confidence >= 0 AND confidence <= 1)),
  review_state text NOT NULL DEFAULT 'candidate',
  consent_record_id uuid,
  FOREIGN KEY (tree_id, media_asset_id) REFERENCES media_asset(tree_id, media_asset_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE
);

CREATE TABLE branch_subscription (
  subscription_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  source_tree_id uuid NOT NULL REFERENCES tree(tree_id),
  target_tree_id uuid NOT NULL REFERENCES tree(tree_id),
  source_root_person_id uuid NOT NULL,
  target_root_person_id uuid NOT NULL,
  sync_mode text NOT NULL CHECK (sync_mode IN ('live_link','copy_subscription')),
  status text NOT NULL DEFAULT 'pending',
  inclusion_rules jsonb NOT NULL DEFAULT '{}'::jsonb,
  last_source_revision bigint,
  created_by uuid REFERENCES app_user(user_id),
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (source_tree_id <> target_tree_id),
  FOREIGN KEY (source_tree_id, source_root_person_id) REFERENCES person(tree_id, person_id),
  FOREIGN KEY (target_tree_id, target_root_person_id) REFERENCES person(tree_id, person_id),
  UNIQUE (subscription_id, source_tree_id, target_tree_id)
);
CREATE TABLE branch_person_mapping (
  subscription_id uuid NOT NULL,
  source_tree_id uuid NOT NULL,
  target_tree_id uuid NOT NULL,
  source_person_id uuid NOT NULL,
  target_person_id uuid NOT NULL,
  last_applied_revision bigint,
  sync_state text NOT NULL DEFAULT 'in_sync',
  PRIMARY KEY (subscription_id, source_person_id),
  UNIQUE (subscription_id, target_person_id),
  FOREIGN KEY (subscription_id, source_tree_id, target_tree_id)
    REFERENCES branch_subscription(subscription_id, source_tree_id, target_tree_id) ON DELETE CASCADE,
  FOREIGN KEY (source_tree_id, source_person_id) REFERENCES person(tree_id, person_id),
  FOREIGN KEY (target_tree_id, target_person_id) REFERENCES person(tree_id, person_id)
);

CREATE TABLE consent_record (
  consent_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  subject_person_id uuid,
  consent_purpose consent_purpose NOT NULL,
  granted_by_user_id uuid REFERENCES app_user(user_id),
  representative_note text,
  consent_text_version text NOT NULL,
  scope jsonb NOT NULL DEFAULT '{}'::jsonb,
  evidence_media_asset_id uuid,
  granted_at timestamptz,
  revoked_at timestamptz,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','granted','denied','revoked','expired')),
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (status <> 'granted' OR granted_at IS NOT NULL),
  CHECK (status <> 'revoked' OR revoked_at IS NOT NULL),
  FOREIGN KEY (tree_id, subject_person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, evidence_media_asset_id) REFERENCES media_asset(tree_id, media_asset_id),
  UNIQUE (tree_id, consent_id)
);
ALTER TABLE media_face_match
  ADD CONSTRAINT fk_media_face_match_consent
  FOREIGN KEY (tree_id, consent_record_id) REFERENCES consent_record(tree_id, consent_id);

CREATE TABLE platform_admin_grant (
  user_id uuid PRIMARY KEY REFERENCES app_user(user_id) ON DELETE CASCADE,
  granted_by uuid REFERENCES app_user(user_id),
  reason text NOT NULL,
  granted_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz
);

CREATE TABLE revision (
  revision_id bigserial PRIMARY KEY,
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  entity_type text NOT NULL,
  entity_id uuid NOT NULL,
  entity_version bigint,
  actor_user_id uuid REFERENCES app_user(user_id),
  change_origin text NOT NULL DEFAULT 'web',
  change_summary text,
  change_set jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_revision_entity ON revision(tree_id, entity_type, entity_id, revision_id DESC);
CREATE TABLE outbox_event (
  outbox_event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid REFERENCES tree(tree_id) ON DELETE CASCADE,
  event_type text NOT NULL,
  schema_version integer NOT NULL DEFAULT 1,
  aggregate_type text NOT NULL,
  aggregate_id uuid NOT NULL,
  payload jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  published_at timestamptz,
  attempts integer NOT NULL DEFAULT 0,
  last_error text
);
CREATE INDEX ix_outbox_pending ON outbox_event(created_at) WHERE published_at IS NULL;

CREATE TABLE integration_connection (
  connection_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  provider_code text NOT NULL,
  user_id uuid REFERENCES app_user(user_id),
  tree_id uuid REFERENCES tree(tree_id),
  enabled boolean NOT NULL DEFAULT false,
  scopes text[] NOT NULL DEFAULT ARRAY[]::text[],
  secret_reference text,
  cursor_state jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE telegram_identity (
  telegram_identity_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id uuid NOT NULL REFERENCES app_user(user_id) ON DELETE CASCADE,
  telegram_user_id bigint NOT NULL UNIQUE,
  chat_id bigint,
  linked_at timestamptz NOT NULL DEFAULT now(),
  notifications_enabled boolean NOT NULL DEFAULT false,
  UNIQUE (user_id)
);
CREATE TABLE reminder_rule (
  reminder_rule_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id uuid NOT NULL REFERENCES app_user(user_id) ON DELETE CASCADE,
  tree_id uuid REFERENCES tree(tree_id) ON DELETE CASCADE,
  event_type text NOT NULL,
  days_before integer NOT NULL DEFAULT 0,
  local_time time NOT NULL DEFAULT '09:00',
  timezone text NOT NULL,
  quiet_hours jsonb NOT NULL DEFAULT '{}'::jsonb,
  rule_config jsonb NOT NULL DEFAULT '{}'::jsonb,
  enabled boolean NOT NULL DEFAULT true
);

-- Collaboration, ingestion, audio and publication tables.
CREATE TABLE tree_invitation (
  invitation_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  invitee_email text NOT NULL,
  proposed_role tree_role NOT NULL,
  token_hash char(64) NOT NULL UNIQUE,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','accepted','expired','revoked')),
  invited_by uuid NOT NULL REFERENCES app_user(user_id),
  expires_at timestamptz NOT NULL,
  accepted_by uuid REFERENCES app_user(user_id),
  accepted_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_tree_invitation_pending ON tree_invitation(tree_id, status, expires_at);

CREATE TABLE import_batch (
  import_batch_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  source_type text NOT NULL CHECK (source_type IN ('myheritage_csv','gedcom','family_tree_builder','social_export','archive_package','manual','other')),
  initiated_by uuid NOT NULL REFERENCES app_user(user_id),
  status text NOT NULL DEFAULT 'received' CHECK (status IN ('received','scanning','parsing','reconciliation','needs_review','approved','committing','succeeded','failed','cancelled')),
  source_manifest jsonb NOT NULL DEFAULT '{}'::jsonb,
  parser_version text,
  options jsonb NOT NULL DEFAULT '{}'::jsonb,
  report jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  approved_by uuid REFERENCES app_user(user_id),
  approved_at timestamptz,
  committed_at timestamptz,
  UNIQUE (tree_id, import_batch_id)
);
CREATE TABLE import_record (
  import_record_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL,
  import_batch_id uuid NOT NULL,
  source_key text,
  source_locator text,
  entity_type text NOT NULL,
  raw_payload jsonb NOT NULL,
  proposed_payload jsonb,
  match_candidates jsonb NOT NULL DEFAULT '[]'::jsonb,
  validation_issues jsonb NOT NULL DEFAULT '[]'::jsonb,
  ai_provenance jsonb NOT NULL DEFAULT '{}'::jsonb,
  decision text NOT NULL DEFAULT 'pending' CHECK (decision IN ('pending','create','link','ignore','reject','committed')),
  target_entity_type text,
  target_entity_id uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tree_id, import_batch_id) REFERENCES import_batch(tree_id, import_batch_id) ON DELETE CASCADE,
  UNIQUE (import_batch_id, source_key, entity_type)
);
CREATE INDEX ix_import_record_review ON import_record(tree_id, import_batch_id, decision);

CREATE TABLE background_job (
  job_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid REFERENCES tree(tree_id) ON DELETE CASCADE,
  initiated_by uuid REFERENCES app_user(user_id),
  job_type text NOT NULL,
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','needs_review','succeeded','failed','cancelled')),
  progress numeric(5,4) NOT NULL DEFAULT 0 CHECK (progress >= 0 AND progress <= 1),
  idempotency_key text,
  input_refs jsonb NOT NULL DEFAULT '{}'::jsonb,
  result_refs jsonb NOT NULL DEFAULT '{}'::jsonb,
  error_code text,
  error_summary text,
  attempts integer NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  started_at timestamptz,
  finished_at timestamptz,
  UNIQUE (tree_id, idempotency_key)
);
CREATE INDEX ix_background_job_queue ON background_job(status, created_at);

CREATE TABLE interview_session (
  interview_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL REFERENCES tree(tree_id) ON DELETE CASCADE,
  title text NOT NULL,
  interview_date_id uuid REFERENCES date_expression(date_expression_id),
  place_id uuid REFERENCES place(place_id),
  interviewer_user_id uuid REFERENCES app_user(user_id),
  description text,
  status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','recorded','transcribing','review','approved','archived')),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tree_id, interview_id)
);
CREATE TABLE interview_participant (
  tree_id uuid NOT NULL,
  interview_id uuid NOT NULL,
  person_id uuid NOT NULL,
  participant_role text NOT NULL DEFAULT 'interviewee',
  PRIMARY KEY (interview_id, person_id, participant_role),
  FOREIGN KEY (tree_id, interview_id) REFERENCES interview_session(tree_id, interview_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE
);
CREATE TABLE interview_recording (
  tree_id uuid NOT NULL,
  interview_id uuid NOT NULL,
  media_asset_id uuid NOT NULL,
  recording_role text NOT NULL DEFAULT 'original_audio',
  PRIMARY KEY (interview_id, media_asset_id),
  FOREIGN KEY (tree_id, interview_id) REFERENCES interview_session(tree_id, interview_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, media_asset_id) REFERENCES media_asset(tree_id, media_asset_id) ON DELETE CASCADE
);
CREATE TABLE transcript (
  transcript_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL,
  media_asset_id uuid NOT NULL,
  language_code text,
  transcript_text text,
  provider_code text,
  status text NOT NULL DEFAULT 'draft' CHECK (status IN ('queued','draft','review','approved','rejected')),
  provenance jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tree_id, media_asset_id) REFERENCES media_asset(tree_id, media_asset_id) ON DELETE CASCADE,
  UNIQUE (tree_id, transcript_id)
);
CREATE TABLE transcript_segment (
  transcript_id uuid NOT NULL REFERENCES transcript(transcript_id) ON DELETE CASCADE,
  segment_no integer NOT NULL,
  start_ms bigint,
  end_ms bigint,
  speaker_label text,
  person_id uuid,
  segment_text text NOT NULL,
  review_state text NOT NULL DEFAULT 'candidate' CHECK (review_state IN ('candidate','accepted','rejected')),
  tree_id uuid NOT NULL,
  PRIMARY KEY (transcript_id, segment_no),
  FOREIGN KEY (tree_id, transcript_id) REFERENCES transcript(tree_id, transcript_id) ON DELETE CASCADE,
  FOREIGN KEY (tree_id, person_id) REFERENCES person(tree_id, person_id),
  CHECK (start_ms IS NULL OR start_ms >= 0),
  CHECK (end_ms IS NULL OR start_ms IS NULL OR end_ms >= start_ms)
);

CREATE TABLE person_publication (
  publication_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tree_id uuid NOT NULL,
  person_id uuid NOT NULL,
  status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published','unpublished','blocked')),
  public_slug text,
  published_sections jsonb NOT NULL DEFAULT '{}'::jsonb,
  approved_by uuid REFERENCES app_user(user_id),
  approved_at timestamptz,
  unpublished_at timestamptz,
  review_note text,
  FOREIGN KEY (tree_id, person_id) REFERENCES person(tree_id, person_id) ON DELETE CASCADE,
  UNIQUE (tree_id, person_id),
  UNIQUE (public_slug)
);

CREATE TABLE notification (
  notification_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id uuid NOT NULL REFERENCES app_user(user_id) ON DELETE CASCADE,
  tree_id uuid REFERENCES tree(tree_id) ON DELETE CASCADE,
  notification_type text NOT NULL,
  payload jsonb NOT NULL DEFAULT '{}'::jsonb,
  scheduled_at timestamptz,
  delivered_at timestamptz,
  read_at timestamptz,
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','sent','read','failed','cancelled')),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_notification_user_inbox ON notification(user_id, status, created_at DESC);

CREATE TABLE security_audit_event (
  audit_event_id bigserial PRIMARY KEY,
  actor_user_id uuid REFERENCES app_user(user_id),
  tree_id uuid REFERENCES tree(tree_id) ON DELETE SET NULL,
  action_code text NOT NULL,
  target_type text,
  target_id uuid,
  request_id text,
  source_channel text NOT NULL,
  outcome text NOT NULL,
  reason text,
  metadata_redacted jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_security_audit_tree_time ON security_audit_event(tree_id, created_at DESC);

-- Revision change_set and import_record raw_payload can contain highly sensitive personal data; they must
-- be protected by the same tree ACL as the current profile and excluded from routine logs.
-- Outbox payloads should carry identifiers and minimal metadata, not full person/media content.
-- Do not infer publication eligibility from a missing date: living_status='unknown' is private.
-- Application policy must require person.living_status='deceased', tree publication enabled,
-- an approved person_publication row, and all field/media privacy checks.

-- Remaining implementation-specific items: row-level security after permission tests,
-- retention/erasure workflows, global-vs-tree dictionary seeding, and a generic branch mapping
-- for events/sources/media once inclusion rules are finalized.

