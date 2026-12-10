// Клиент исследовательского слоя EP-007: архивы, источники, цитаты,
// утверждения, доказательства, медиа, места и точки карты.
//
// Контракт — обработчики apps/api/internal/{source,assertion,media,place}.
// Парсеры терпимы к отсутствующим необязательным полям, но не придумывают
// идентификаторы: запись без id отбрасывается.

import { apiFetch, ApiError } from './client';
import type {
  Assertion,
  AssertionEvidence,
  AssertionPredicate,
  AssertionStatus,
  AssertionSubjectType,
  Citation,
  CoordSource,
  EvidenceDirection,
  MapPoint,
  MediaKind,
  MediaLink,
  MediaLinkRole,
  MediaObject,
  MediaTargetType,
  Place,
  PlaceDetail,
  PlaceKind,
  PlaceName,
  Repository,
  RepositoryKind,
  Source,
  SourceKind,
} from './types';

/** Тело создания источника (POST /trees/{treeId}/sources). */
export interface SourceInput {
  title: string;
  repositoryId?: string;
  kind?: SourceKind;
  author?: string;
  publication?: string;
  year?: number;
  url?: string;
  archiveReference?: string;
  license?: string;
  accessTerms?: string;
  notes?: string;
}

/** Тело создания цитаты (POST /sources/{sourceId}/citations). */
export interface CitationInput {
  page?: string;
  sheet?: string;
  quote?: string;
  interpretation?: string;
}

/** Тело создания утверждения (POST /trees/{treeId}/assertions). */
export interface AssertionInput {
  subjectType: AssertionSubjectType;
  subjectId: string;
  predicate: AssertionPredicate;
  value: Record<string, unknown>;
  displayText: string;
  status: AssertionStatus;
}

/** Тело привязки цитаты к утверждению (POST /assertions/{id}/evidence). */
export interface EvidenceInput {
  citationId: string;
  direction: EvidenceDirection;
  note?: string;
}

/** Поля загрузки медиа (POST /trees/{treeId}/media, multipart). */
export interface MediaUploadInput {
  file: File;
  caption?: string;
  kind?: MediaKind;
  sourceId?: string;
}

/** Тело привязки медиа (POST /media/{id}/links). */
export interface MediaLinkInput {
  targetType: MediaTargetType;
  targetId: string;
  role?: MediaLinkRole;
  position?: number;
}

/** Тело создания места (POST /trees/{treeId}/places). */
export interface PlaceInput {
  parentId?: string;
  kind?: PlaceKind;
  latitude?: number;
  longitude?: number;
  coordSource?: CoordSource;
  license?: string;
  notes?: string;
}

/** Тело добавления исторического названия (POST /places/{id}/names). */
export interface PlaceNameInput {
  name: string;
  language?: string;
  transliteration?: string;
  periodStart?: number;
  periodEnd?: number;
  preferred?: boolean;
}

type JsonObject = Record<string, unknown>;

const SOURCE_KINDS: readonly SourceKind[] = [
  'document',
  'book',
  'article',
  'website',
  'interview',
  'record',
  'photograph',
  'other',
];

const REPOSITORY_KINDS: readonly RepositoryKind[] = [
  'archive',
  'fond',
  'opis',
  'delo',
  'library',
  'registry',
  'museum',
  'website',
  'other',
];

const ASSERTION_PREDICATES: readonly AssertionPredicate[] = [
  'name',
  'birth',
  'death',
  'sex',
  'parent',
  'partner',
  'event',
  'residence',
  'occupation',
  'religion',
  'education',
  'military',
  'property',
  'burial',
  'other',
];

const ASSERTION_STATUSES: readonly AssertionStatus[] = [
  'unverified',
  'hypothesis',
  'probable',
  'confirmed',
  'disputed',
  'refuted',
];

const SUBJECT_TYPES: readonly AssertionSubjectType[] = ['person', 'event', 'union', 'place'];

const MEDIA_KINDS: readonly MediaKind[] = ['document', 'photo', 'audio', 'video', 'other'];

const MEDIA_TARGET_TYPES: readonly MediaTargetType[] = [
  'person',
  'event',
  'union',
  'source',
  'citation',
  'place',
];

const MEDIA_LINK_ROLES: readonly MediaLinkRole[] = [
  'portrait',
  'document',
  'illustration',
  'other',
];

const PLACE_KINDS: readonly PlaceKind[] = [
  'country',
  'region',
  'district',
  'city',
  'town',
  'village',
  'church',
  'cemetery',
  'estate',
  'other',
];

function isRecord(value: unknown): value is JsonObject {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function pickString(source: JsonObject, ...keys: string[]): string | undefined {
  for (const key of keys) {
    const value = source[key];
    if (typeof value === 'string' && value.trim() !== '') {
      return value;
    }
  }
  return undefined;
}

function pickNullableString(source: JsonObject, ...keys: string[]): string | null {
  return pickString(source, ...keys) ?? null;
}

function pickNumber(source: JsonObject, ...keys: string[]): number | undefined {
  for (const key of keys) {
    const value = source[key];
    if (typeof value === 'number' && Number.isFinite(value)) {
      return value;
    }
  }
  return undefined;
}

function pickNullableNumber(source: JsonObject, ...keys: string[]): number | null {
  return pickNumber(source, ...keys) ?? null;
}

function pickBoolean(source: JsonObject, ...keys: string[]): boolean | undefined {
  for (const key of keys) {
    const value = source[key];
    if (typeof value === 'boolean') {
      return value;
    }
  }
  return undefined;
}

function itemsFrom(value: unknown, ...keys: string[]): unknown[] {
  if (Array.isArray(value)) {
    return value;
  }
  if (!isRecord(value)) {
    return [];
  }
  for (const key of keys) {
    const items = value[key];
    if (Array.isArray(items)) {
      return items;
    }
  }
  return [];
}

/** Значение из набора или запасное: неизвестное значение не ломает карточку. */
function oneOf<T extends string>(
  value: unknown,
  allowed: readonly T[],
  fallback: T,
): T {
  if (typeof value !== 'string') {
    return fallback;
  }
  return (allowed as readonly string[]).includes(value) ? (value as T) : fallback;
}

function unwrap(payload: unknown, key: string): unknown {
  if (isRecord(payload) && payload[key] !== undefined) {
    return payload[key];
  }
  return payload;
}

/** Разобрать единицу хранения архива (GET /repositories/{id}). */
export function parseRepository(value: unknown): Repository | null {
  if (!isRecord(value)) {
    return null;
  }
  const id = pickString(value, 'id', 'repositoryId', 'repository_id');
  if (id === undefined) {
    return null;
  }

  const repository: Repository = {
    id,
    treeId: pickString(value, 'treeId', 'tree_id') ?? '',
    parentId: pickNullableString(value, 'parentId', 'parent_id'),
    kind: oneOf(value.kind, REPOSITORY_KINDS, 'other'),
    name: pickString(value, 'name', 'title') ?? '',
    referenceCode: pickString(value, 'referenceCode', 'reference_code') ?? '',
    placeId: pickNullableString(value, 'placeId', 'place_id'),
    notes: pickString(value, 'notes') ?? '',
  };
  const version = pickNumber(value, 'version');
  if (version !== undefined) {
    repository.version = version;
  }
  return repository;
}

/** Разобрать список единиц хранения `{repositories}`. */
export function parseRepositoryList(value: unknown): Repository[] {
  const items = itemsFrom(value, 'repositories', 'items');
  const result: Repository[] = [];
  for (const item of items) {
    const repository = parseRepository(item);
    if (repository !== null) {
      result.push(repository);
    }
  }
  return result;
}

/** Разобрать источник (GET /sources/{id}). */
export function parseSource(value: unknown): Source | null {
  if (!isRecord(value)) {
    return null;
  }
  const id = pickString(value, 'id', 'sourceId', 'source_id');
  if (id === undefined) {
    return null;
  }

  const source: Source = {
    id,
    treeId: pickString(value, 'treeId', 'tree_id') ?? '',
    repositoryId: pickNullableString(value, 'repositoryId', 'repository_id'),
    kind: oneOf(value.kind, SOURCE_KINDS, 'other'),
    title: pickString(value, 'title', 'name') ?? '',
    author: pickString(value, 'author') ?? '',
    publication: pickString(value, 'publication') ?? '',
    year: pickNullableNumber(value, 'year'),
    url: pickString(value, 'url') ?? '',
    archiveReference: pickString(value, 'archiveReference', 'archive_reference') ?? '',
    license: pickString(value, 'license') ?? '',
    accessTerms: pickString(value, 'accessTerms', 'access_terms') ?? '',
    notes: pickString(value, 'notes') ?? '',
  };
  const version = pickNumber(value, 'version');
  if (version !== undefined) {
    source.version = version;
  }
  return source;
}

/** Разобрать список источников `{sources}`. */
export function parseSourceList(value: unknown): Source[] {
  const items = itemsFrom(value, 'sources', 'items');
  const result: Source[] = [];
  for (const item of items) {
    const source = parseSource(item);
    if (source !== null) {
      result.push(source);
    }
  }
  return result;
}

/** Разобрать цитату (GET /citations/{id}). */
export function parseCitation(value: unknown): Citation | null {
  if (!isRecord(value)) {
    return null;
  }
  const id = pickString(value, 'id', 'citationId', 'citation_id');
  if (id === undefined) {
    return null;
  }

  const citation: Citation = {
    id,
    treeId: pickString(value, 'treeId', 'tree_id') ?? '',
    sourceId: pickString(value, 'sourceId', 'source_id') ?? '',
    page: pickString(value, 'page') ?? '',
    sheet: pickString(value, 'sheet') ?? '',
    quote: pickString(value, 'quote') ?? '',
    interpretation: pickString(value, 'interpretation') ?? '',
    fragment: value.fragment ?? null,
  };
  const version = pickNumber(value, 'version');
  if (version !== undefined) {
    citation.version = version;
  }
  return citation;
}

/** Разобрать список цитат `{citations}`. */
export function parseCitationList(value: unknown): Citation[] {
  const items = itemsFrom(value, 'citations', 'items');
  const result: Citation[] = [];
  for (const item of items) {
    const citation = parseCitation(item);
    if (citation !== null) {
      result.push(citation);
    }
  }
  return result;
}

/** Разобрать утверждение (GET /assertions/{id}). */
export function parseAssertion(value: unknown): Assertion | null {
  if (!isRecord(value)) {
    return null;
  }
  const id = pickString(value, 'id', 'assertionId', 'assertion_id');
  if (id === undefined) {
    return null;
  }

  const rawValue = value.value;
  return {
    id,
    treeId: pickString(value, 'treeId', 'tree_id') ?? '',
    subjectType: oneOf(value.subjectType ?? value.subject_type, SUBJECT_TYPES, 'person'),
    subjectId: pickString(value, 'subjectId', 'subject_id') ?? '',
    predicate: oneOf(value.predicate, ASSERTION_PREDICATES, 'other'),
    value: isRecord(rawValue) ? rawValue : {},
    displayText:
      pickString(value, 'displayText', 'display_text') ?? '',
    status: oneOf(value.status, ASSERTION_STATUSES, 'unverified'),
    authorUserId: pickNullableString(value, 'authorUserId', 'author_user_id'),
    version: pickNumber(value, 'version') ?? 1,
  };
}

/** Разобрать список утверждений `{assertions}`. */
export function parseAssertionList(value: unknown): Assertion[] {
  const items = itemsFrom(value, 'assertions', 'items');
  const result: Assertion[] = [];
  for (const item of items) {
    const assertion = parseAssertion(item);
    if (assertion !== null) {
      result.push(assertion);
    }
  }
  return result;
}

/** Разобрать доказательство утверждения (GET /assertions/{id}/evidence). */
export function parseEvidence(value: unknown): AssertionEvidence | null {
  if (!isRecord(value)) {
    return null;
  }
  const assertionId = pickString(value, 'assertionId', 'assertion_id', 'assertion');
  const citationId = pickString(value, 'citationId', 'citation_id', 'citation');
  if (assertionId === undefined || citationId === undefined) {
    return null;
  }
  return {
    assertionId,
    citationId,
    direction: value.direction === 'refutes' ? 'refutes' : 'supports',
    note: pickString(value, 'note') ?? '',
  };
}

/** Разобрать список доказательств `{evidence}`. */
export function parseEvidenceList(value: unknown): AssertionEvidence[] {
  const items = itemsFrom(value, 'evidence', 'items');
  const result: AssertionEvidence[] = [];
  for (const item of items) {
    const evidence = parseEvidence(item);
    if (evidence !== null) {
      result.push(evidence);
    }
  }
  return result;
}

/** Разобрать медиаобъект (GET /media/{id}). */
export function parseMediaObject(value: unknown): MediaObject | null {
  if (!isRecord(value)) {
    return null;
  }
  const id = pickString(value, 'id', 'mediaId', 'media_id');
  if (id === undefined) {
    return null;
  }
  return {
    id,
    treeId: pickString(value, 'treeId', 'tree_id') ?? '',
    kind: oneOf(value.kind, MEDIA_KINDS, 'other'),
    originalName: pickString(value, 'originalName', 'original_name') ?? '',
    mime: pickString(value, 'mime', 'mimeType', 'mime_type') ?? '',
    sizeBytes: pickNumber(value, 'sizeBytes', 'size_bytes') ?? 0,
    sha256: pickString(value, 'sha256') ?? '',
    width: pickNumber(value, 'width') ?? 0,
    height: pickNumber(value, 'height') ?? 0,
    caption: pickString(value, 'caption') ?? '',
    sourceId: pickNullableString(value, 'sourceId', 'source_id'),
    uploadedBy: pickNullableString(value, 'uploadedBy', 'uploaded_by'),
  };
}

/** Разобрать список медиа `{media}`. */
export function parseMediaList(value: unknown): MediaObject[] {
  const items = itemsFrom(value, 'media', 'items');
  const result: MediaObject[] = [];
  for (const item of items) {
    const object = parseMediaObject(item);
    if (object !== null) {
      result.push(object);
    }
  }
  return result;
}

/** Разобрать привязку медиа (POST /media/{id}/links). */
export function parseMediaLink(value: unknown): MediaLink | null {
  if (!isRecord(value)) {
    return null;
  }
  const mediaId = pickString(value, 'mediaId', 'media_id');
  const targetId = pickString(value, 'targetId', 'target_id');
  const targetType = value.targetType ?? value.target_type;
  if (
    mediaId === undefined ||
    targetId === undefined ||
    typeof targetType !== 'string' ||
    !(MEDIA_TARGET_TYPES as readonly string[]).includes(targetType)
  ) {
    return null;
  }
  return {
    mediaId,
    targetType: targetType as MediaTargetType,
    targetId,
    role: oneOf(value.role, MEDIA_LINK_ROLES, 'other'),
    position: pickNumber(value, 'position') ?? 0,
  };
}

/** Разобрать место (GET /places/{id}, без названий). */
export function parsePlace(value: unknown): Place | null {
  if (!isRecord(value)) {
    return null;
  }
  const id = pickString(value, 'id', 'placeId', 'place_id');
  if (id === undefined) {
    return null;
  }
  return {
    id,
    treeId: pickString(value, 'treeId', 'tree_id') ?? '',
    parentId: pickNullableString(value, 'parentId', 'parent_id'),
    kind: oneOf(value.kind, PLACE_KINDS, 'other'),
    latitude: pickNullableNumber(value, 'latitude', 'lat'),
    longitude: pickNullableNumber(value, 'longitude', 'lon', 'lng'),
    coordSource: pickString(value, 'coordSource', 'coord_source') ?? '',
    license: pickString(value, 'license') ?? '',
    notes: pickString(value, 'notes') ?? '',
    version: pickNumber(value, 'version') ?? 1,
  };
}

/** Разобрать список мест `{places}`. */
export function parsePlaceList(value: unknown): Place[] {
  const items = itemsFrom(value, 'places', 'items');
  const result: Place[] = [];
  for (const item of items) {
    const place = parsePlace(item);
    if (place !== null) {
      result.push(place);
    }
  }
  return result;
}

/** Разобрать историческое название места (GET /places/{id}/names). */
export function parsePlaceName(value: unknown): PlaceName | null {
  if (!isRecord(value)) {
    return null;
  }
  const id = pickString(value, 'id', 'nameId', 'name_id');
  const placeId = pickString(value, 'placeId', 'place_id');
  const name = pickString(value, 'name');
  if (id === undefined || placeId === undefined || name === undefined) {
    return null;
  }
  return {
    id,
    treeId: pickString(value, 'treeId', 'tree_id') ?? '',
    placeId,
    name,
    language: pickString(value, 'language') ?? '',
    transliteration: pickString(value, 'transliteration') ?? '',
    periodStart: pickNullableNumber(value, 'periodStart', 'period_start'),
    periodEnd: pickNullableNumber(value, 'periodEnd', 'period_end'),
    preferred: pickBoolean(value, 'preferred', 'isPreferred', 'is_preferred') ?? false,
  };
}

/** Разобрать список названий `{names}`. */
export function parsePlaceNameList(value: unknown): PlaceName[] {
  const items = itemsFrom(value, 'names', 'items');
  const result: PlaceName[] = [];
  for (const item of items) {
    const name = parsePlaceName(item);
    if (name !== null) {
      result.push(name);
    }
  }
  return result;
}

/** Разобрать место вместе с названиями (GET /places/{id}). */
export function parsePlaceDetail(value: unknown): PlaceDetail | null {
  const place = parsePlace(value);
  if (place === null || !isRecord(value)) {
    return null;
  }
  return { ...place, names: parsePlaceNameList(value) };
}

/** Разобрать точку карты (GET /trees/{treeId}/map). */
export function parseMapPoint(value: unknown): MapPoint | null {
  if (!isRecord(value)) {
    return null;
  }
  const id = pickString(value, 'id', 'placeId', 'place_id');
  const latitude = pickNumber(value, 'latitude', 'lat');
  const longitude = pickNumber(value, 'longitude', 'lon', 'lng');
  if (id === undefined || latitude === undefined || longitude === undefined) {
    return null;
  }
  return {
    id,
    display: pickString(value, 'display', 'name') ?? '',
    kind: oneOf(value.kind, PLACE_KINDS, 'other'),
    latitude,
    longitude,
  };
}

/** Разобрать список точек карты `{points}`. */
export function parseMapPointList(value: unknown): MapPoint[] {
  const items = itemsFrom(value, 'points', 'items');
  const result: MapPoint[] = [];
  for (const item of items) {
    const point = parseMapPoint(item);
    if (point !== null) {
      result.push(point);
    }
  }
  return result;
}

function invalidResponse(what: string): ApiError {
  return new ApiError(500, 'invalid_response', `Сервер вернул ${what} без идентификатора.`);
}

function pathWithQuery(base: string, params: URLSearchParams): string {
  const query = params.toString();
  return query === '' ? base : `${base}?${query}`;
}

/** Единицы хранения дерева для иерархии архива. */
export async function listRepositories(treeId: string): Promise<Repository[]> {
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/repositories`,
  );
  return parseRepositoryList(payload);
}

/** Источники дерева; `query` — фильтр по названию (`?q=`). */
export async function listSources(
  treeId: string,
  query = '',
): Promise<Source[]> {
  const params = new URLSearchParams();
  const trimmed = query.trim();
  if (trimmed !== '') {
    params.set('q', trimmed);
  }
  const payload = await apiFetch<unknown>(
    pathWithQuery(`/trees/${encodeURIComponent(treeId)}/sources`, params),
  );
  return parseSourceList(payload);
}

/** Карточка источника. */
export async function getSource(sourceId: string): Promise<Source> {
  const payload = await apiFetch<unknown>(`/sources/${encodeURIComponent(sourceId)}`);
  const source = parseSource(payload);
  if (source === null) {
    throw invalidResponse('источник');
  }
  return source;
}

/** Создать источник; поля передаются как есть, пустые не отправляются. */
export async function createSource(
  treeId: string,
  input: SourceInput,
): Promise<Source> {
  const body: Record<string, unknown> = { title: input.title };
  if (input.repositoryId !== undefined) {
    body.repositoryId = input.repositoryId;
  }
  if (input.kind !== undefined) {
    body.kind = input.kind;
  }
  for (const key of [
    'author',
    'publication',
    'url',
    'archiveReference',
    'license',
    'accessTerms',
    'notes',
  ] as const) {
    const value = input[key];
    if (value !== undefined) {
      body[key] = value;
    }
  }
  if (input.year !== undefined) {
    body.year = input.year;
  }
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/sources`,
    { method: 'POST', body: JSON.stringify(body) },
  );
  const source = parseSource(payload);
  if (source === null) {
    throw invalidResponse('источник');
  }
  return source;
}

/** Цитаты источника. */
export async function listCitations(sourceId: string): Promise<Citation[]> {
  const payload = await apiFetch<unknown>(
    `/sources/${encodeURIComponent(sourceId)}/citations`,
  );
  return parseCitationList(payload);
}

/** Карточка цитаты — нужна для показа привязанных доказательств. */
export async function getCitation(citationId: string): Promise<Citation> {
  const payload = await apiFetch<unknown>(`/citations/${encodeURIComponent(citationId)}`);
  const citation = parseCitation(payload);
  if (citation === null) {
    throw invalidResponse('цитата');
  }
  return citation;
}

/** Добавить цитату к источнику. */
export async function createCitation(
  sourceId: string,
  input: CitationInput,
): Promise<Citation> {
  const payload = await apiFetch<unknown>(
    `/sources/${encodeURIComponent(sourceId)}/citations`,
    {
      method: 'POST',
      body: JSON.stringify({
        page: input.page ?? '',
        sheet: input.sheet ?? '',
        quote: input.quote ?? '',
        interpretation: input.interpretation ?? '',
      }),
    },
  );
  const citation = parseCitation(payload);
  if (citation === null) {
    throw invalidResponse('цитата');
  }
  return citation;
}

/** Утверждения субъекта: `subjectType` и `subjectId` обязательны. */
export async function listAssertions(
  treeId: string,
  subjectType: AssertionSubjectType,
  subjectId: string,
): Promise<Assertion[]> {
  const params = new URLSearchParams({ subjectType, subjectId });
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/assertions?${params.toString()}`,
  );
  return parseAssertionList(payload);
}

/** Создать утверждение о субъекте. */
export async function createAssertion(
  treeId: string,
  input: AssertionInput,
): Promise<Assertion> {
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/assertions`,
    {
      method: 'POST',
      body: JSON.stringify({
        subjectType: input.subjectType,
        subjectId: input.subjectId,
        predicate: input.predicate,
        value: input.value,
        displayText: input.displayText,
        status: input.status,
      }),
    },
  );
  const assertion = parseAssertion(unwrap(payload, 'assertion'));
  if (assertion === null) {
    throw invalidResponse('утверждение');
  }
  return assertion;
}

/** Доказательства утверждения (привязанные цитаты). */
export async function listEvidence(assertionId: string): Promise<AssertionEvidence[]> {
  const payload = await apiFetch<unknown>(
    `/assertions/${encodeURIComponent(assertionId)}/evidence`,
  );
  return parseEvidenceList(payload);
}

/** Привязать цитату к утверждению как поддержку или опровержение. */
export async function addEvidence(
  assertionId: string,
  input: EvidenceInput,
): Promise<AssertionEvidence> {
  const payload = await apiFetch<unknown>(
    `/assertions/${encodeURIComponent(assertionId)}/evidence`,
    {
      method: 'POST',
      body: JSON.stringify({
        citationId: input.citationId,
        direction: input.direction,
        note: input.note ?? '',
      }),
    },
  );
  const evidence = parseEvidence(unwrap(payload, 'evidence'));
  if (evidence === null) {
    throw invalidResponse('доказательство');
  }
  return evidence;
}

/** Медиаобъекты дерева; `kind` — необязательный фильтр. */
export async function listMedia(
  treeId: string,
  kind?: MediaKind,
): Promise<MediaObject[]> {
  const params = new URLSearchParams();
  if (kind !== undefined) {
    params.set('kind', kind);
  }
  const payload = await apiFetch<unknown>(
    pathWithQuery(`/trees/${encodeURIComponent(treeId)}/media`, params),
  );
  return parseMediaList(payload);
}

/** Карточка медиаобъекта. */
export async function getMedia(mediaId: string): Promise<MediaObject> {
  const payload = await apiFetch<unknown>(`/media/${encodeURIComponent(mediaId)}`);
  const object = parseMediaObject(payload);
  if (object === null) {
    throw invalidResponse('медиаобъект');
  }
  return object;
}

/**
 * Загрузить файл в дерево. Тело — multipart/form-data, обязательное поле
 * `file`; `kind`, `caption` и `sourceId` необязательны. Повторная загрузка
 * того же файла возвращает существующий объект со статусом 200.
 */
export async function uploadMedia(
  treeId: string,
  input: MediaUploadInput,
): Promise<MediaObject> {
  const form = new FormData();
  form.append('file', input.file);
  if (input.caption !== undefined && input.caption.trim() !== '') {
    form.append('caption', input.caption.trim());
  }
  if (input.kind !== undefined) {
    form.append('kind', input.kind);
  }
  if (input.sourceId !== undefined && input.sourceId !== '') {
    form.append('sourceId', input.sourceId);
  }
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/media`,
    { method: 'POST', body: form },
  );
  const object = parseMediaObject(payload);
  if (object === null) {
    throw invalidResponse('медиаобъект');
  }
  return object;
}

/** Адрес оригинала: `/api/v1/media/{id}/content` под сессионной cookie. */
export function mediaContentUrl(mediaId: string): string {
  return `/api/v1/media/${encodeURIComponent(mediaId)}/content`;
}

/** Привязать медиаобъект к персоне, событию, источнику и т. п. */
export async function linkMedia(
  mediaId: string,
  input: MediaLinkInput,
): Promise<MediaLink> {
  const payload = await apiFetch<unknown>(
    `/media/${encodeURIComponent(mediaId)}/links`,
    {
      method: 'POST',
      body: JSON.stringify({
        targetType: input.targetType,
        targetId: input.targetId,
        role: input.role ?? 'other',
        position: input.position ?? 0,
      }),
    },
  );
  const link = parseMediaLink(payload);
  if (link === null) {
    throw invalidResponse('привязка');
  }
  return link;
}

/** Места дерева; `query` — поиск по названиям (`?q=`). */
export async function listPlaces(treeId: string, query = ''): Promise<Place[]> {
  const params = new URLSearchParams();
  const trimmed = query.trim();
  if (trimmed !== '') {
    params.set('q', trimmed);
  }
  const payload = await apiFetch<unknown>(
    pathWithQuery(`/trees/${encodeURIComponent(treeId)}/places`, params),
  );
  return parsePlaceList(payload);
}

/** Место вместе с историческими названиями. */
export async function getPlace(placeId: string): Promise<PlaceDetail> {
  const payload = await apiFetch<unknown>(`/places/${encodeURIComponent(placeId)}`);
  const place = parsePlaceDetail(payload);
  if (place === null) {
    throw invalidResponse('место');
  }
  return place;
}

/** Исторические названия места. */
export async function listPlaceNames(placeId: string): Promise<PlaceName[]> {
  const payload = await apiFetch<unknown>(
    `/places/${encodeURIComponent(placeId)}/names`,
  );
  return parsePlaceNameList(payload);
}

/** Создать место. Координаты передаются только вместе. */
export async function createPlace(
  treeId: string,
  input: PlaceInput,
): Promise<Place> {
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/places`,
    {
      method: 'POST',
      body: JSON.stringify({
        parentId: input.parentId ?? null,
        kind: input.kind ?? 'other',
        latitude: input.latitude ?? null,
        longitude: input.longitude ?? null,
        coordSource: input.coordSource ?? 'manual',
        license: input.license ?? '',
        notes: input.notes ?? '',
      }),
    },
  );
  const place = parsePlace(payload);
  if (place === null) {
    throw invalidResponse('место');
  }
  return place;
}

/** Добавить историческое название месту. */
export async function addPlaceName(
  placeId: string,
  input: PlaceNameInput,
): Promise<PlaceName> {
  const payload = await apiFetch<unknown>(
    `/places/${encodeURIComponent(placeId)}/names`,
    {
      method: 'POST',
      body: JSON.stringify({
        name: input.name,
        language: input.language ?? '',
        transliteration: input.transliteration ?? '',
        periodStart: input.periodStart ?? null,
        periodEnd: input.periodEnd ?? null,
        preferred: input.preferred ?? false,
      }),
    },
  );
  const name = parsePlaceName(payload);
  if (name === null) {
    throw invalidResponse('название места');
  }
  return name;
}

/** Точки карты дерева: только места с координатами. */
export async function listMapPoints(treeId: string): Promise<MapPoint[]> {
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/map`,
  );
  return parseMapPointList(payload);
}
