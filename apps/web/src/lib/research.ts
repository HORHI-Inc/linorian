// Подписи и вспомогательные функции исследовательских экранов EP-007:
// источники, цитаты, утверждения, медиа и места. Все подписи — русские,
// значения перечислений приходят из API в нижнем регистре.

import type {
  Assertion,
  AssertionPredicate,
  AssertionStatus,
  Citation,
  CoordSource,
  EvidenceDirection,
  MediaKind,
  MediaLinkRole,
  MediaObject,
  MediaTargetType,
  Place,
  PlaceKind,
  PlaceName,
  Repository,
  RepositoryKind,
  Role,
  Source,
  SourceKind,
} from '../api/types';

/** Подписи видов источников. */
export const SOURCE_KIND_LABELS: Record<SourceKind, string> = {
  document: 'Документ',
  book: 'Книга',
  article: 'Статья',
  website: 'Веб-сайт',
  interview: 'Интервью',
  record: 'Запись',
  photograph: 'Фотография',
  other: 'Другое',
};

/** Подписи видов единиц хранения. */
export const REPOSITORY_KIND_LABELS: Record<RepositoryKind, string> = {
  archive: 'Архив',
  fond: 'Фонд',
  opis: 'Опись',
  delo: 'Дело',
  library: 'Библиотека',
  registry: 'Реестр',
  museum: 'Музей',
  website: 'Веб-сайт',
  other: 'Другое',
};

/** Подписи статусов утверждений. */
export const ASSERTION_STATUS_LABELS: Record<AssertionStatus, string> = {
  unverified: 'Не проверено',
  hypothesis: 'Предположение',
  probable: 'Вероятно',
  confirmed: 'Подтверждено',
  disputed: 'Спорно',
  refuted: 'Опровергнуто',
};

/** Порядок статусов в форме добавления. */
export const ASSERTION_STATUS_ORDER: readonly AssertionStatus[] = [
  'unverified',
  'hypothesis',
  'probable',
  'confirmed',
  'disputed',
  'refuted',
];

/**
 * Статусы, которые закрывают вопрос об истинности. Их вправе выставлять
 * только tree_admin и editor: researcher создаёт гипотезы, но не подтверждает
 * и не опровергает утверждения (EP-007 §5).
 */
export const RESTRICTED_ASSERTION_STATUSES: readonly AssertionStatus[] = [
  'confirmed',
  'disputed',
  'refuted',
];

/** Можно ли роли выставлять данный статус утверждения. */
export function canSetAssertionStatus(role: Role, status: AssertionStatus): boolean {
  if (!RESTRICTED_ASSERTION_STATUSES.includes(status)) {
    return true;
  }
  return role === 'tree_admin' || role === 'editor';
}

/** Статусы, доступные роли в форме добавления. */
export function availableAssertionStatuses(role: Role): AssertionStatus[] {
  return ASSERTION_STATUS_ORDER.filter((status) => canSetAssertionStatus(role, status));
}

/** Подписи предикатов утверждения. */
export const ASSERTION_PREDICATE_LABELS: Record<AssertionPredicate, string> = {
  name: 'Имя',
  birth: 'Рождение',
  death: 'Смерть',
  sex: 'Пол',
  parent: 'Родитель',
  partner: 'Партнёр',
  event: 'Событие',
  residence: 'Место жительства',
  occupation: 'Занятие',
  religion: 'Вероисповедание',
  education: 'Образование',
  military: 'Военная служба',
  property: 'Собственность',
  burial: 'Погребение',
  other: 'Другое',
};

/** Порядок предикатов в форме добавления. */
export const ASSERTION_PREDICATE_ORDER: readonly AssertionPredicate[] = [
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

/** Подписи направлений доказательства. */
export const EVIDENCE_DIRECTION_LABELS: Record<EvidenceDirection, string> = {
  supports: 'Подтверждает',
  refutes: 'Опровергает',
};

/** Подписи видов медиа. */
export const MEDIA_KIND_LABELS: Record<MediaKind, string> = {
  document: 'Документ',
  photo: 'Фотография',
  audio: 'Аудио',
  video: 'Видео',
  other: 'Другое',
};

/** Подписи целей привязки медиа. */
export const MEDIA_TARGET_LABELS: Record<MediaTargetType, string> = {
  person: 'Персона',
  event: 'Событие',
  union: 'Союз',
  source: 'Источник',
  citation: 'Цитата',
  place: 'Место',
};

/** Подписи ролей медиа при привязке. */
export const MEDIA_ROLE_LABELS: Record<MediaLinkRole, string> = {
  portrait: 'Портрет',
  document: 'Документ',
  illustration: 'Иллюстрация',
  other: 'Другое',
};

/** Подписи видов мест. */
export const PLACE_KIND_LABELS: Record<PlaceKind, string> = {
  country: 'Страна',
  region: 'Регион',
  district: 'Район',
  city: 'Город',
  town: 'Городок',
  village: 'Село',
  church: 'Церковь',
  cemetery: 'Кладбище',
  estate: 'Имение',
  other: 'Другое',
};

/** Порядок видов мест в форме создания. */
export const PLACE_KIND_ORDER: readonly PlaceKind[] = [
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

/** Подписи источников координат. */
export const COORD_SOURCE_LABELS: Record<CoordSource, string> = {
  manual: 'Введено вручную',
  wikidata: 'Wikidata',
  osm: 'OpenStreetMap',
  other: 'Другое',
};

/** Подпись статуса утверждения. */
export function assertionStatusLabel(assertion: Assertion): string {
  return ASSERTION_STATUS_LABELS[assertion.status];
}

/** CSS-класс бейджа статуса. */
export function assertionStatusClass(assertion: Assertion): string {
  return `badge--assertion-${assertion.status}`;
}

/** Подпись предиката утверждения. */
export function assertionPredicateLabel(assertion: Assertion): string {
  return ASSERTION_PREDICATE_LABELS[assertion.predicate];
}

/** Текст утверждения: явный displayText, иначе значение как JSON. */
export function assertionDisplayText(assertion: Assertion): string {
  const text = assertion.displayText.trim();
  if (text !== '') {
    return text;
  }
  const keys = Object.keys(assertion.value);
  if (keys.length === 0) {
    return 'Значение не указано';
  }
  try {
    return JSON.stringify(assertion.value);
  } catch {
    return 'Значение не указано';
  }
}

/** Название источника для списков и выбора. */
export function sourceDisplayName(source: Source): string {
  const title = source.title.trim();
  return title === '' ? 'Источник без названия' : title;
}

/** Подпись единицы хранения с её шифром. */
export function repositoryDisplayName(repository: Repository): string {
  const code = repository.referenceCode.trim();
  if (code === '') {
    return repository.name;
  }
  return `${repository.name} (${code})`;
}

/**
 * Путь от корня архива к выбранной единице хранения. Возвращает пустой
 * массив, если единица не найдена; цикл родительских ссылок обрывается,
 * чтобы повреждённые данные не подвесили страницу.
 */
export function repositoryTrail(
  repositories: readonly Repository[],
  repositoryId: string | null,
): Repository[] {
  if (repositoryId === null) {
    return [];
  }
  const byId = new Map(repositories.map((repository) => [repository.id, repository]));
  const trail: Repository[] = [];
  const seen = new Set<string>();
  let current = byId.get(repositoryId);
  while (current !== undefined && !seen.has(current.id)) {
    seen.add(current.id);
    trail.push(current);
    current = current.parentId === null ? undefined : byId.get(current.parentId);
  }
  return trail.reverse();
}

/** Короткая подпись цитаты: страница, лист и начало цитаты. */
export function citationSummary(citation: Citation): string {
  const parts: string[] = [];
  if (citation.page.trim() !== '') {
    parts.push(`с. ${citation.page.trim()}`);
  }
  if (citation.sheet.trim() !== '') {
    parts.push(`л. ${citation.sheet.trim()}`);
  }
  const place = parts.join(', ');
  const quote = citation.quote.trim();
  if (quote === '') {
    return place === '' ? 'Цитата без текста' : place;
  }
  const short = quote.length > 90 ? `${quote.slice(0, 90)}…` : quote;
  return place === '' ? `«${short}»` : `${place} — «${short}»`;
}

/** Годы названия места: «1687–1917», «с 1687», «до 1917» или пусто. */
export function placeNamePeriod(name: PlaceName): string {
  const start = name.periodStart;
  const end = name.periodEnd;
  if (start !== null && end !== null) {
    return `${start}–${end}`;
  }
  if (start !== null) {
    return `с ${start}`;
  }
  if (end !== null) {
    return `до ${end}`;
  }
  return '';
}

/** Название места для списка: предпочтительное, первое историческое или пусто. */
export function placeDisplayName(
  place: Place,
  names: readonly PlaceName[],
): string {
  const preferred = names.find((name) => name.preferred) ?? names[0];
  if (preferred === undefined) {
    return `Место ${place.id.slice(0, 8)}`;
  }
  return preferred.name;
}

/** Полное имя места с периодом: «Санкт-Петербург (1703–1914)». */
export function placeNameWithPeriod(name: PlaceName): string {
  const period = placeNamePeriod(name);
  return period === '' ? name.name : `${name.name} (${period})`;
}

/** Координаты места в виде «55.75000, 37.61000» или пусто. */
export function placeCoordinates(place: Place): string {
  if (place.latitude === null || place.longitude === null) {
    return '';
  }
  return `${place.latitude.toFixed(5)}, ${place.longitude.toFixed(5)}`;
}

/** Размер файла в человекочитаемом виде. */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) {
    return '—';
  }
  if (bytes < 1024) {
    return `${bytes} Б`;
  }
  const units = ['КБ', 'МБ', 'ГБ'] as const;
  let value = bytes / 1024;
  let unitIndex = 0;
  while (value >= 1024 && unitIndex < units.length - 1) {
    value /= 1024;
    unitIndex += 1;
  }
  const rounded = value >= 10 ? Math.round(value) : Math.round(value * 10) / 10;
  return `${String(rounded).replace('.', ',')} ${units[unitIndex]}`;
}

/** Короткая контрольная сумма для карточки: первые 12 знаков. */
export function shortSha256(sha256: string): string {
  const trimmed = sha256.trim();
  if (trimmed.length <= 12) {
    return trimmed;
  }
  return `${trimmed.slice(0, 12)}…`;
}

/** Является ли медиаобъект изображением (можно показать превью). */
export function mediaIsImage(media: MediaObject): boolean {
  return media.mime.startsWith('image/');
}

/** Название медиаобъекта: подпись, имя файла или заглушка. */
export function mediaDisplayName(media: MediaObject): string {
  const caption = media.caption.trim();
  if (caption !== '') {
    return caption;
  }
  const name = media.originalName.trim();
  return name === '' ? 'Без названия' : name;
}

/** Подпись года источника: «1868» или пусто. */
export function sourceYearLabel(source: Source): string {
  return source.year === null ? '' : String(source.year);
}
