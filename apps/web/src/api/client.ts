import type {
  DateExpression,
  LivingStatus,
  Person,
  PersonEvent,
  PersonName,
  SearchHit,
  Sex,
  Tree,
  TreeWithRole,
  User,
} from './types';

/**
 * Ответ списка деревьев в контракте M1: `{ "trees": [...] }`.
 * Вынесен отдельно, чтобы тип не путался с массивом деревьев в приложении.
 */
export interface TreeListPayload {
  trees: Tree[];
}

/** Тело создания и изменения имени персоны. */
export interface PersonNameInput {
  kind?: string;
  given?: string;
  surname?: string;
  patronymic?: string;
  preferred?: boolean;
}

/** Тело создания персоны: первое имя обязательно, остальное — по умолчанию. */
export interface PersonCreateInput {
  name: PersonNameInput;
  sex: Sex;
  livingStatus: LivingStatus;
}

/** Дата события в запросе: исходная строка и точность. */
export interface EventDateInput {
  raw: string;
  calendar?: string;
  precision?: string;
  qualifier?: string;
}

/** Тело создания события: тип, необязательная дата и участники. */
export interface EventCreateInput {
  kind: string;
  customKind?: string;
  date?: EventDateInput;
  placeText?: string;
  description?: string;
  participants: Array<{ personId: string; role: string }>;
}

/** Ошибка API: HTTP-статус, стабильный код и сообщение для пользователя. */
export class ApiError extends Error {
  readonly status: number;

  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

type JsonObject = Record<string, unknown>;

const API_PREFIX = '/api/v1';
const NETWORK_ERROR_MESSAGE =
  'Нет связи с сервером. Проверьте соединение и повторите попытку.';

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

function pickBoolean(source: JsonObject, ...keys: string[]): boolean | undefined {
  for (const key of keys) {
    const value = source[key];
    if (typeof value === 'boolean') {
      return value;
    }
  }
  return undefined;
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

function pickArray(source: JsonObject, ...keys: string[]): unknown[] | undefined {
  for (const key of keys) {
    const value = source[key];
    if (Array.isArray(value)) {
      return value;
    }
  }
  return undefined;
}

function pickRecord(source: JsonObject, ...keys: string[]): JsonObject | undefined {
  for (const key of keys) {
    const value = source[key];
    if (isRecord(value)) {
      return value;
    }
  }
  return undefined;
}

function errorDetails(payload: unknown, status: number): { code: string; message: string } {
  const fallbackMessage = `Запрос не выполнен (HTTP ${status}).`;
  if (isRecord(payload) && isRecord(payload.error)) {
    const code = pickString(payload.error, 'code') ?? 'http_error';
    const message = pickString(payload.error, 'message') ?? fallbackMessage;
    return { code, message };
  }
  return { code: 'http_error', message: fallbackMessage };
}

/**
 * Запрос к API под общим префиксом `/api/v1`.
 *
 * `path` передаётся относительно префикса: `apiFetch('/trees')` уйдёт на
 * `/api/v1/trees`. Cookie сессии отправляются всегда (`credentials: 'include'`),
 * тело и ответ — JSON. Ошибка контракта `{"error": {"code", "message"}}`
 * превращается в {@link ApiError}; сетевая ошибка — в `ApiError` со статусом 0.
 */
export async function apiFetch<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (!headers.has('Accept')) {
    headers.set('Accept', 'application/json');
  }
  // FormData отправляется как есть: браузер сам ставит Content-Type с boundary,
  // а JSON-заголовок сломал бы разбор multipart на сервере (загрузка медиа).
  const isFormData = typeof FormData !== 'undefined' && init.body instanceof FormData;
  if (init.body !== undefined && !isFormData && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }

  let response: Response;
  try {
    response = await fetch(`${API_PREFIX}${path}`, {
      ...init,
      headers,
      credentials: 'include',
    });
  } catch {
    throw new ApiError(0, 'network_error', NETWORK_ERROR_MESSAGE);
  }

  if (response.status === 204) {
    return undefined as T;
  }

  const rawBody = await response.text();
  let payload: unknown = null;
  if (rawBody !== '') {
    try {
      payload = JSON.parse(rawBody) as unknown;
    } catch {
      payload = null;
    }
  }

  if (!response.ok) {
    const { code, message } = errorDetails(payload, response.status);
    throw new ApiError(response.status, code, message);
  }

  return payload as T;
}

/** Вход по email и паролю. Cookie сессии ставит сервер. */
export async function login(email: string, password: string): Promise<User> {
  return apiFetch<User>('/auth/login', {
    method: 'POST',
    body: JSON.stringify({ email, password }),
  });
}

/**
 * Регистрация учётной записи.
 *
 * Успех — 201 и созданная учётная запись; сессию сервер не открывает, после
 * регистрации клиент входит через {@link login}. Повторный email — 409
 * `email_taken`.
 */
export async function register(
  email: string,
  password: string,
  displayName: string,
): Promise<User> {
  return apiFetch<User>('/auth/register', {
    method: 'POST',
    body: JSON.stringify({ email, password, displayName }),
  });
}

/** Выход: отзывает сессию, если она есть; сервер отвечает 204. */
export async function logout(): Promise<void> {
  await apiFetch<void>('/auth/logout', { method: 'POST' });
}

/** Текущая учётная запись или ApiError(401), если сессии нет. */
export async function me(): Promise<User> {
  return apiFetch<User>('/users/me');
}

/** Деревья, где пользователь владелец или участник. */
export async function listTrees(): Promise<Tree[]> {
  const payload = await apiFetch<TreeListPayload>('/trees');
  return Array.isArray(payload.trees) ? payload.trees : [];
}

/** Создать дерево; создатель становится владельцем и tree_admin. */
export async function createTree(name: string): Promise<Tree> {
  return apiFetch<Tree>('/trees', {
    method: 'POST',
    body: JSON.stringify({ name }),
  });
}

/** Дерево и роль текущего пользователя в нём. */
export async function getTree(treeId: string): Promise<TreeWithRole> {
  return apiFetch<TreeWithRole>(`/trees/${encodeURIComponent(treeId)}`);
}

/**
 * Персоны дерева.
 *
 * `GET /trees/{treeId}/persons` в M2 отдаёт `{persons, total}` без имён:
 * имя живёт отдельной сущностью и приходит в карточке. Поэтому для персон
 * без имени список догружает `/persons/{id}`. Это временный N+1 до контракта
 * 0.5.0 — после него имя должно появиться в списке, и догрузка отключится
 * сама: персоны с именем пропускаются.
 */
export async function listPersons(treeId: string): Promise<Person[]> {
  const payload = await apiFetch<unknown>(`/trees/${encodeURIComponent(treeId)}/persons`);
  return enrichPersons(parsePersonList(payload));
}

async function enrichPersons(persons: Person[]): Promise<Person[]> {
  const withoutNames = persons.filter((person) => person.names.length === 0);
  if (withoutNames.length === 0) {
    return persons;
  }

  const details = await Promise.allSettled(
    withoutNames.map((person) => getPerson(person.id)),
  );
  const byId = new Map<string, Person>();
  for (const detail of details) {
    if (detail.status === 'fulfilled') {
      byId.set(detail.value.id, detail.value);
    }
  }
  return persons.map((person) =>
    person.names.length === 0 ? (byId.get(person.id) ?? person) : person,
  );
}

/** Карточка персоны по `/persons/{personId}`. */
export async function getPerson(personId: string): Promise<Person> {
  const payload = await apiFetch<unknown>(`/persons/${encodeURIComponent(personId)}`);
  const person = parsePerson(payload);
  if (person.id === '') {
    throw new ApiError(500, 'invalid_response', 'Сервер вернул персону без идентификатора.');
  }
  return person;
}

/**
 * События персоны по `/persons/{personId}/events`.
 *
 * Это отдельная выборка: карточка `GET /persons/{id}` имён и событий не
 * содержит. Ответ — `{events: [...]}`.
 */
export async function getPersonEvents(personId: string): Promise<PersonEvent[]> {
  const payload = await apiFetch<unknown>(
    `/persons/${encodeURIComponent(personId)}/events`,
  );
  return parseEventList(payload);
}

/**
 * Создать персону с первым именем.
 *
 * `POST /trees/{treeId}/persons` возвращает персону без имён и событий —
 * карточка догрузит их отдельными запросами.
 */
export async function createPerson(
  treeId: string,
  input: PersonCreateInput,
): Promise<Person> {
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/persons`,
    { method: 'POST', body: JSON.stringify(input) },
  );
  const person = parsePerson(payload);
  if (person.id === '') {
    throw new ApiError(500, 'invalid_response', 'Сервер вернул персону без идентификатора.');
  }
  return person;
}

/** Добавить персоне вариант имени. */
export async function addPersonName(
  personId: string,
  input: PersonNameInput,
): Promise<void> {
  await apiFetch<unknown>(`/persons/${encodeURIComponent(personId)}/names`, {
    method: 'POST',
    body: JSON.stringify(input),
  });
}

/** Создать событие с участником-субъектом; возвращает созданное событие. */
export async function createEvent(
  treeId: string,
  input: EventCreateInput,
): Promise<PersonEvent | null> {
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/events`,
    { method: 'POST', body: JSON.stringify(input) },
  );
  return parsePersonEvent(payload);
}

/**
 * Поиск персон по имени внутри дерева.
 *
 * Ответ — `{hits: [{personId, display, score, ...}]}`; отдаём совпадения как
 * есть, чтобы панель поиска показывала краткое имя и ссылку на карточку.
 */
export async function searchPersons(
  treeId: string,
  query: string,
): Promise<SearchHit[]> {
  const params = new URLSearchParams({ q: query });
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/search?${params.toString()}`,
  );
  return parseSearchHits(payload);
}

function parseSex(value: unknown): Sex {
  if (value === 'male' || value === 'female' || value === 'unknown') {
    return value;
  }
  if (typeof value === 'string') {
    const code = value.toUpperCase();
    if (code === 'M') {
      return 'male';
    }
    if (code === 'F') {
      return 'female';
    }
  }
  return 'unknown';
}

function parseLivingStatus(value: unknown): LivingStatus {
  if (value === 'living' || value === 'deceased' || value === 'unknown') {
    return value;
  }
  return 'unknown';
}

function parseDateExpression(value: unknown): DateExpression | null {
  if (!isRecord(value)) {
    return null;
  }

  const date: DateExpression = {
    raw: pickString(value, 'raw', 'rawText', 'raw_text') ?? '',
  };

  const calendar = pickString(value, 'calendar');
  if (calendar !== undefined) {
    date.calendar = calendar;
  }
  const precision = pickString(value, 'precision');
  if (precision !== undefined) {
    date.precision = precision;
  }
  const qualifier = pickString(value, 'qualifier');
  if (qualifier !== undefined) {
    date.qualifier = qualifier;
  }
  const earliest = pickString(value, 'earliest', 'earliestDate', 'earliest_date');
  if (earliest !== undefined) {
    date.earliest = earliest;
  }
  const latest = pickString(value, 'latest', 'latestDate', 'latest_date');
  if (latest !== undefined) {
    date.latest = latest;
  }
  const comment = pickString(value, 'comment');
  if (comment !== undefined) {
    date.comment = comment;
  }

  if (date.raw === '' && date.earliest === undefined && date.latest === undefined) {
    return null;
  }
  return date;
}

function parsePersonName(value: unknown): PersonName | null {
  if (typeof value === 'string') {
    const fullText = value.trim();
    return fullText === '' ? null : { fullText };
  }
  if (!isRecord(value)) {
    return null;
  }

  const given = pickString(value, 'given', 'givenNames', 'given_names');
  const surname = pickString(value, 'surname', 'familyName', 'family_name');
  const patronymic = pickString(value, 'patronymic');
  const parts = [surname, given, patronymic].filter(
    (part): part is string => part !== undefined,
  );
  // API хранит fullText в нижнем регистре для поиска, поэтому для показа
  // собираем имя из частей в порядке «фамилия имя отчество».
  const composed = parts.join(' ');
  const fullText =
    composed !== ''
      ? composed
      : (pickString(value, 'fullText', 'full_text', 'displayName', 'display_name') ?? '');

  if (fullText === '') {
    return null;
  }

  const name: PersonName = { fullText };
  const id = pickString(value, 'id', 'nameId', 'name_id');
  if (id !== undefined) {
    name.id = id;
  }
  const kind = pickString(value, 'kind', 'nameType', 'name_type');
  if (kind !== undefined) {
    name.kind = kind;
  }
  if (given !== undefined) {
    name.given = given;
  }
  if (surname !== undefined) {
    name.surname = surname;
  }
  if (patronymic !== undefined) {
    name.patronymic = patronymic;
  }
  const isPreferred = pickBoolean(value, 'isPreferred', 'is_preferred', 'preferred');
  if (isPreferred !== undefined) {
    name.isPreferred = isPreferred;
  }
  return name;
}

function parsePersonEvent(value: unknown): PersonEvent | null {
  if (!isRecord(value)) {
    return null;
  }

  const kind = pickString(value, 'kind', 'type', 'eventType', 'event_type') ?? 'custom';
  const event: PersonEvent = { kind };

  const id = pickString(value, 'id', 'eventId', 'event_id');
  if (id !== undefined) {
    event.id = id;
  }
  const customKind = pickString(value, 'customKind', 'custom_kind');
  if (customKind !== undefined) {
    event.customKind = customKind;
  }
  const date = parseDateExpression(
    pickRecord(value, 'date', 'dateExpression', 'date_expression'),
  );
  if (date !== null) {
    event.date = date;
  }
  const placeText = pickString(value, 'placeText', 'place_text', 'place');
  if (placeText !== undefined) {
    event.placeText = placeText;
  }
  const description = pickString(value, 'description');
  if (description !== undefined) {
    event.description = description;
  }
  return event;
}

/** Разобрать персону из ответа API, принимая варианты имён полей M2. */
export function parsePerson(value: unknown): Person {
  const source = isRecord(value) ? value : {};

  let namesRaw = pickArray(source, 'names', 'personNames', 'person_names') ?? [];
  if (namesRaw.length === 0) {
    const singleName = pickRecord(source, 'name', 'preferredName', 'preferred_name');
    if (singleName !== undefined) {
      namesRaw = [singleName];
    }
  }
  if (namesRaw.length === 0) {
    const displayName = pickString(source, 'displayName', 'display_name', 'fullName', 'full_name');
    namesRaw = displayName === undefined ? [] : [displayName];
  }
  const names = namesRaw
    .map(parsePersonName)
    .filter((name): name is PersonName => name !== null);

  const eventsRaw = pickArray(source, 'events', 'personEvents', 'person_events') ?? [];
  const events = eventsRaw
    .map(parsePersonEvent)
    .filter((event): event is PersonEvent => event !== null);

  const person: Person = {
    id: pickString(source, 'id', 'personId', 'person_id') ?? '',
    sex: parseSex(source['sex'] ?? source['sexCode'] ?? source['sex_code']),
    livingStatus: parseLivingStatus(
      source['livingStatus'] ?? source['living_status'],
    ),
    names,
    events,
  };

  const treeId = pickString(source, 'treeId', 'tree_id');
  if (treeId !== undefined) {
    person.treeId = treeId;
  }
  const visibility = pickString(source, 'visibility');
  if (visibility !== undefined) {
    person.visibility = visibility;
  }
  const version = pickNumber(source, 'version');
  if (version !== undefined) {
    person.version = version;
  }
  const notes = pickString(source, 'notes');
  if (notes !== undefined) {
    person.notes = notes;
  }

  const birthDate =
    parseDateExpression(pickRecord(source, 'birthDate', 'birth_date')) ??
    events.find((event) => event.kind === 'birth')?.date ??
    null;
  if (birthDate !== null) {
    person.birthDate = birthDate;
  }
  const deathDate =
    parseDateExpression(pickRecord(source, 'deathDate', 'death_date')) ??
    events.find((event) => event.kind === 'death')?.date ??
    null;
  if (deathDate !== null) {
    person.deathDate = deathDate;
  }

  return person;
}

/**
 * Разобрать список персон: массив, `{items}`, `{persons}` или `{results}`.
 * Элемент поиска вида `{person, name, score}` тоже принимается.
 */
export function parsePersonList(value: unknown): Person[] {
  const items = Array.isArray(value)
    ? value
    : isRecord(value)
      ? (pickArray(value, 'items', 'persons', 'results') ?? [])
      : [];

  const persons: Person[] = [];
  for (const item of items) {
    const raw = isRecord(item) && isRecord(item.person) ? item.person : item;
    const person = parsePerson(raw);
    if (person.id !== '') {
      persons.push(person);
    }
  }
  return persons;
}

/** Разобрать список событий: массив, `{events}` или `{items}`. */
export function parseEventList(value: unknown): PersonEvent[] {
  const items = Array.isArray(value)
    ? value
    : isRecord(value)
      ? (pickArray(value, 'events', 'items', 'results') ?? [])
      : [];

  const events: PersonEvent[] = [];
  for (const item of items) {
    const event = parsePersonEvent(item);
    if (event !== null) {
      events.push(event);
    }
  }
  return events;
}

function parseSearchHit(value: unknown): SearchHit | null {
  if (!isRecord(value)) {
    return null;
  }
  const personId = pickString(value, 'personId', 'person_id', 'id');
  if (personId === undefined) {
    return null;
  }

  const given = pickString(value, 'given', 'givenNames', 'given_names');
  const surname = pickString(value, 'surname', 'familyName', 'family_name');
  const display =
    pickString(value, 'display', 'displayName', 'display_name', 'fullText', 'full_text') ??
    [given, surname].filter((part): part is string => part !== undefined).join(' ');

  const hit: SearchHit = { personId, display };
  const nameId = pickString(value, 'nameId', 'name_id');
  if (nameId !== undefined) {
    hit.nameId = nameId;
  }
  if (given !== undefined) {
    hit.given = given;
  }
  if (surname !== undefined) {
    hit.surname = surname;
  }
  const patronymic = pickString(value, 'patronymic');
  if (patronymic !== undefined) {
    hit.patronymic = patronymic;
  }
  const score = pickNumber(value, 'score');
  if (score !== undefined) {
    hit.score = score;
  }
  return hit;
}

/** Разобрать ответ поиска `{hits: [...]}` (для совместимости — `results`). */
export function parseSearchHits(value: unknown): SearchHit[] {
  const items = Array.isArray(value)
    ? value
    : isRecord(value)
      ? (pickArray(value, 'hits', 'results', 'items') ?? [])
      : [];

  const hits: SearchHit[] = [];
  for (const item of items) {
    const hit = parseSearchHit(item);
    if (hit !== null) {
      hits.push(hit);
    }
  }
  return hits;
}

