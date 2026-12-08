import { describe, expect, it } from 'vitest';
import { parsePerson, parsePersonList } from './client';

const DETAIL = {
  id: '11111111-1111-1111-1111-111111111111',
  treeId: '22222222-2222-2222-2222-222222222222',
  sex: 'male',
  livingStatus: 'deceased',
  visibility: 'tree',
  birthDateId: '33333333-3333-3333-3333-333333333333',
  deathDateId: null,
  notes: '',
  version: 1,
  createdAt: '2026-12-09T00:00:00Z',
  updatedAt: '2026-12-09T00:00:00Z',
  name: {
    id: '44444444-4444-4444-4444-444444444444',
    treeId: '22222222-2222-2222-2222-222222222222',
    personId: '11111111-1111-1111-1111-111111111111',
    kind: 'birth',
    given: 'Иван',
    surname: 'Романов',
    patronymic: 'Фёдорович',
    language: 'ru',
    script: 'cyrillic',
    preferred: true,
    fullText: 'романов иван федорович',
  },
  names: [
    {
      id: '44444444-4444-4444-4444-444444444444',
      treeId: '22222222-2222-2222-2222-222222222222',
      personId: '11111111-1111-1111-1111-111111111111',
      kind: 'birth',
      given: 'Иван',
      surname: 'Романов',
      patronymic: 'Фёдорович',
      language: 'ru',
      script: 'cyrillic',
      preferred: true,
      fullText: 'романов иван федорович',
    },
  ],
};

describe('parsePerson', () => {
  it('собирает отображаемое имя из частей, а не из lowercase fullText', () => {
    const person = parsePerson(DETAIL);
    expect(person.id).toBe(DETAIL.id);
    expect(person.names).toHaveLength(1);
    expect(person.names[0]?.fullText).toBe('Романов Иван Фёдорович');
    expect(person.names[0]?.isPreferred).toBe(true);
  });

  it('читает список персон из {persons, total}', () => {
    expect(parsePersonList({ persons: [DETAIL], total: 1 })).toHaveLength(1);
  });
});