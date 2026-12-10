// Типы ответов API LINORIAN. Источник контракта — docs/api/openapi.yaml;
// маршруты персон M2 описаны в docs/specs/EP-005-genealogy-core.md и до
// фиксации OpenAPI 0.5.0 разбираются терпимо к именам полей (см. client.ts).

/** Роль участия пользователя в дереве. */
export type Role = 'tree_admin' | 'editor' | 'researcher' | 'viewer';

/** Видимость дерева. */
export type TreeVisibility = 'private' | 'public';

/** Учётная запись (GET /users/me, POST /auth/login). */
export interface User {
  id: string;
  email: string;
  displayName: string;
  isPlatformAdmin: boolean;
  createdAt: string;
}

/** Дерево без роли текущего пользователя. */
export interface Tree {
  id: string;
  name: string;
  ownerUserId: string;
  visibility: TreeVisibility;
}

/** Дерево вместе с ролью текущего пользователя (GET /trees/{treeId}). */
export interface TreeWithRole extends Tree {
  role: Role;
}

/** Пол персоны. */
export type Sex = 'male' | 'female' | 'unknown';

/** Статус жизни персоны. */
export type LivingStatus = 'living' | 'deceased' | 'unknown';

/** Дата как выражение: исходная строка + точность + календарь + интервал. */
export interface DateExpression {
  /** Исходная строка из источника или ручного ввода; сохраняется всегда. */
  raw: string;
  calendar?: string;
  precision?: string;
  qualifier?: string;
  earliest?: string | null;
  latest?: string | null;
  comment?: string | null;
}

/** Вариант имени персоны. */
export interface PersonName {
  id?: string;
  kind?: string;
  given?: string;
  surname?: string;
  patronymic?: string;
  /** Полное имя для отображения и поиска. */
  fullText: string;
  isPreferred?: boolean;
}

/** Событие персоны. */
export interface PersonEvent {
  id?: string;
  /** birth | death | marriage | divorce | residence | education | occupation | military | migration | award | custom */
  kind: string;
  customKind?: string | null;
  date?: DateExpression | null;
  placeText?: string | null;
  description?: string | null;
}

/**
 * Совпадение поиска по именам (`GET /trees/{treeId}/search`).
 *
 * `display` — краткое «Имя Фамилия»; отчество приходит отдельно и в
 * отображение не входит.
 */
export interface SearchHit {
  personId: string;
  nameId?: string;
  display: string;
  surname?: string;
  given?: string;
  patronymic?: string;
  score?: number;
}

/** Вид единицы хранения в иерархии архива. */
export type RepositoryKind =
  | 'archive'
  | 'fond'
  | 'opis'
  | 'delo'
  | 'library'
  | 'registry'
  | 'museum'
  | 'website'
  | 'other';

/** Вид источника (EP-007, миграция 00010). */
export type SourceKind =
  | 'document'
  | 'book'
  | 'article'
  | 'website'
  | 'interview'
  | 'record'
  | 'photograph'
  | 'other';

/** Единица хранения архива: архив, фонд, опись, дело или библиотечная запись. */
export interface Repository {
  id: string;
  treeId: string;
  parentId: string | null;
  kind: RepositoryKind;
  name: string;
  referenceCode: string;
  placeId: string | null;
  notes: string;
  version?: number;
}

/** Источник: документ, книга, запись или интервью, к которому ведёт цитата. */
export interface Source {
  id: string;
  treeId: string;
  repositoryId: string | null;
  kind: SourceKind;
  title: string;
  author: string;
  publication: string;
  year: number | null;
  url: string;
  archiveReference: string;
  license: string;
  accessTerms: string;
  notes: string;
  version?: number;
}

/** Цитата из источника: страница, лист, текст и интерпретация. */
export interface Citation {
  id: string;
  treeId: string;
  sourceId: string;
  page: string;
  sheet: string;
  quote: string;
  interpretation: string;
  /** Выделенный фрагмент (jsonb) или null, если фрагмент не задан. */
  fragment: unknown;
  version?: number;
}

/** Статус достоверности утверждения. */
export type AssertionStatus =
  | 'unverified'
  | 'hypothesis'
  | 'probable'
  | 'confirmed'
  | 'disputed'
  | 'refuted';

/** Предикат утверждения: о чём именно утверждение. */
export type AssertionPredicate =
  | 'name'
  | 'birth'
  | 'death'
  | 'sex'
  | 'parent'
  | 'partner'
  | 'event'
  | 'residence'
  | 'occupation'
  | 'religion'
  | 'education'
  | 'military'
  | 'property'
  | 'burial'
  | 'other';

/** Субъект утверждения. */
export type AssertionSubjectType = 'person' | 'event' | 'union' | 'place';

/** Утверждение о субъекте с версией, статусом и автором. */
export interface Assertion {
  id: string;
  treeId: string;
  subjectType: AssertionSubjectType;
  subjectId: string;
  predicate: AssertionPredicate;
  /** Структурированное значение; верхний уровень — JSON-объект. */
  value: Record<string, unknown>;
  displayText: string;
  status: AssertionStatus;
  authorUserId: string | null;
  version: number;
}

/** Направление доказательства: подтверждает или опровергает. */
export type EvidenceDirection = 'supports' | 'refutes';

/** Привязка цитаты к утверждению. */
export interface AssertionEvidence {
  assertionId: string;
  citationId: string;
  direction: EvidenceDirection;
  note: string;
}

/** Вид медиаобъекта. */
export type MediaKind = 'document' | 'photo' | 'audio' | 'video' | 'other';

/** Тип цели привязки медиа. */
export type MediaTargetType =
  | 'person'
  | 'event'
  | 'union'
  | 'source'
  | 'citation'
  | 'place';

/** Роль медиа при привязке к сущности. */
export type MediaLinkRole = 'portrait' | 'document' | 'illustration' | 'other';

/** Медиаобъект: скан, фото, аудио или видео в дереве. */
export interface MediaObject {
  id: string;
  treeId: string;
  kind: MediaKind;
  originalName: string;
  mime: string;
  sizeBytes: number;
  sha256: string;
  width: number;
  height: number;
  caption: string;
  sourceId: string | null;
  uploadedBy: string | null;
}

/** Привязка медиаобъекта к персоне, событию, источнику или другому объекту. */
export interface MediaLink {
  mediaId: string;
  targetType: MediaTargetType;
  targetId: string;
  role: MediaLinkRole;
  position: number;
}

/** Вид места. */
export type PlaceKind =
  | 'country'
  | 'region'
  | 'district'
  | 'city'
  | 'town'
  | 'village'
  | 'church'
  | 'cemetery'
  | 'estate'
  | 'other';

/** Источник координат места. */
export type CoordSource = 'manual' | 'wikidata' | 'osm' | 'other';

/** Место: населённый пункт, церковь, кладбище или иная географическая точка. */
export interface Place {
  id: string;
  treeId: string;
  parentId: string | null;
  kind: PlaceKind;
  latitude: number | null;
  longitude: number | null;
  coordSource: string;
  license: string;
  notes: string;
  version: number;
}

/** Историческое название места с периодом применимости. */
export interface PlaceName {
  id: string;
  treeId: string;
  placeId: string;
  name: string;
  language: string;
  transliteration: string;
  periodStart: number | null;
  periodEnd: number | null;
  preferred: boolean;
}

/** Место вместе со всеми названиями (GET /places/{placeId}). */
export interface PlaceDetail extends Place {
  names: PlaceName[];
}

/** Точка карты из GET /trees/{treeId}/map. */
export interface MapPoint {
  id: string;
  display: string;
  kind: PlaceKind;
  latitude: number;
  longitude: number;
}

/** Персона в объёме, который нужен карточке и списку дерева. */
export interface Person {
  id: string;
  treeId?: string;
  sex: Sex;
  livingStatus: LivingStatus;
  visibility?: string;
  version?: number;
  names: PersonName[];
  events: PersonEvent[];
  notes?: string | null;
  birthDate?: DateExpression | null;
  deathDate?: DateExpression | null;
}
