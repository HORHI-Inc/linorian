import type { DateExpression, Person, PersonEvent, PersonName } from '../api/types';

const EVENT_KIND_LABELS: Record<string, string> = {
  birth: 'Рождение',
  death: 'Смерть',
  marriage: 'Брак',
  divorce: 'Развод',
  residence: 'Место жительства',
  education: 'Образование',
  occupation: 'Работа',
  military: 'Военная служба',
  migration: 'Переезд',
  award: 'Награда',
  custom: 'Событие',
};

const NAME_KIND_LABELS: Record<string, string> = {
  birth: 'При рождении',
  married: 'В браке',
  alias: 'Псевдоним',
  patronymic: 'По отчеству',
  religious: 'Религиозное',
  other: 'Другое',
};

const SEX_LABELS = {
  male: 'Мужской',
  female: 'Женский',
  unknown: 'Неизвестно',
} as const;

const LIVING_STATUS_LABELS = {
  living: 'Живой',
  deceased: 'Умерший',
  unknown: 'Неизвестно',
} as const;

/** Предпочтительное имя персоны или первое известное. */
export function personDisplayName(person: Person): string {
  const preferred = person.names.find((name) => name.isPreferred) ?? person.names[0];
  if (preferred === undefined) {
    return 'Имя неизвестно';
  }
  return preferred.fullText.trim() === '' ? 'Имя неизвестно' : preferred.fullText;
}

/** Инициалы для аватара: первые буквы первых двух слов имени. */
export function personInitials(person: Person): string {
  const name = personDisplayName(person);
  if (name === 'Имя неизвестно') {
    return '?';
  }
  return name
    .split(/\s+/)
    .filter((part) => part !== '')
    .slice(0, 2)
    .map((part) => part.charAt(0).toLocaleUpperCase('ru-RU'))
    .join('');
}

/** Подпись статуса жизни. */
export function livingStatusLabel(person: Person): string {
  return LIVING_STATUS_LABELS[person.livingStatus];
}

/** Подпись пола. */
export function sexLabel(person: Person): string {
  return SEX_LABELS[person.sex];
}

/** Подпись типа имени. */
export function nameKindLabel(name: PersonName): string {
  return name.kind === undefined ? NAME_KIND_LABELS.other : (NAME_KIND_LABELS[name.kind] ?? name.kind);
}

/** Текст даты: исходная строка, иначе интервал или границы. */
export function dateExpressionLabel(date: DateExpression | null | undefined): string {
  if (date === null || date === undefined) {
    return '';
  }
  if (date.raw.trim() !== '') {
    return date.raw.trim();
  }
  const earliest = date.earliest ?? '';
  const latest = date.latest ?? '';
  if (earliest !== '' && latest !== '' && earliest !== latest) {
    return `${earliest} — ${latest}`;
  }
  return earliest !== '' ? earliest : latest;
}

/** Год события для хронологии; пустая строка, если год не выводится. */
export function eventYear(event: PersonEvent): string {
  const raw = dateExpressionLabel(event.date);
  const match = raw.match(/\d{4}/);
  if (match !== null) {
    return match[0];
  }
  return '';
}

function dateYear(date: DateExpression | null | undefined): string {
  const label = dateExpressionLabel(date);
  return label.match(/\d{4}/)?.[0] ?? '';
}

/** Годы жизни для шапки: «1900 — 1970», «р. 1900» или пустая строка. */
export function personLifeDates(person: Person): string {
  const birth = dateExpressionLabel(person.birthDate);
  const death = dateExpressionLabel(person.deathDate);
  if (birth !== '' && death !== '') {
    return `${birth} — ${death}`;
  }
  if (birth !== '') {
    return `р. ${birth}`;
  }
  if (death !== '') {
    return `ум. ${death}`;
  }
  return '';
}

/** Короткий диапазон годов для списка персон. */
export function personLifespan(person: Person): string {
  const birth = dateYear(person.birthDate);
  const death = dateYear(person.deathDate);
  if (birth !== '' && death !== '') {
    return `${birth} — ${death}`;
  }
  if (birth !== '') {
    return `р. ${birth}`;
  }
  if (death !== '') {
    return `ум. ${death}`;
  }
  return '';
}

/** Название типа события по-русски. */
export function eventKindLabel(event: PersonEvent): string {
  if (event.kind === 'custom' && event.customKind !== undefined && event.customKind !== null) {
    return event.customKind;
  }
  return EVENT_KIND_LABELS[event.kind] ?? event.kind;
}

/** Сортировка хронологии по году; события без года уходят в конец. */
export function sortEvents(events: PersonEvent[]): PersonEvent[] {
  return [...events].sort((left, right) => {
    const leftYear = eventYear(left);
    const rightYear = eventYear(right);
    if (leftYear === '' && rightYear === '') {
      return 0;
    }
    if (leftYear === '') {
      return 1;
    }
    if (rightYear === '') {
      return -1;
    }
    return Number(leftYear) - Number(rightYear);
  });
}
