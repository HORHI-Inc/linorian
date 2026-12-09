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
