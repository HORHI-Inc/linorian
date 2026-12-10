import { fireEvent, render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import type { Role } from '../api/types';
import { jsonResponse, requestUrl, stubFetch } from '../test/http';
import { AssertionsPanel } from './AssertionsPanel';

const TREE_ID = '22222222-2222-2222-2222-222222222221';
const PERSON_ID = '11111111-1111-1111-1111-111111111111';
const ASSERTION_ID = 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa';
const CITATION_ID = 'cccccccc-cccc-cccc-cccc-cccccccccccc';
const SOURCE_ID = '55555555-5555-5555-5555-555555555555';

const SOURCE = {
  id: SOURCE_ID,
  treeId: TREE_ID,
  repositoryId: null,
  kind: 'book',
  title: 'Метрические книги',
  author: '',
  publication: '',
  year: 1868,
  url: '',
  archiveReference: '',
  license: '',
  accessTerms: '',
  notes: '',
  version: 1,
};

const ASSERTION = {
  id: ASSERTION_ID,
  treeId: TREE_ID,
  subjectType: 'person',
  subjectId: PERSON_ID,
  predicate: 'birth',
  value: { text: '1868, Царское Село' },
  displayText: '1868, Царское Село',
  status: 'confirmed',
  authorUserId: null,
  version: 2,
};

const EVIDENCE = {
  assertionId: ASSERTION_ID,
  citationId: CITATION_ID,
  direction: 'supports',
  note: '',
};

const CITATION = {
  id: CITATION_ID,
  treeId: TREE_ID,
  sourceId: SOURCE_ID,
  page: '12',
  sheet: '',
  quote: 'родился в 1868 году',
  interpretation: '',
  fragment: null,
};

const ASSERTIONS_URL = `/api/v1/trees/${TREE_ID}/assertions?subjectType=person&subjectId=${PERSON_ID}`;
const SOURCES_URL = `/api/v1/trees/${TREE_ID}/sources`;
const EVIDENCE_URL = `/api/v1/assertions/${ASSERTION_ID}/evidence`;
const CITATION_URL = `/api/v1/citations/${CITATION_ID}`;

type ExtraHandler = (url: string, init?: RequestInit) => Response | undefined;

function stubAssertionsApi(extra: ExtraHandler = () => undefined) {
  return stubFetch((input, init) => {
    const url = requestUrl(input);
    const custom = extra(url, init);
    if (custom !== undefined) {
      return custom;
    }
    if (url === ASSERTIONS_URL) {
      return jsonResponse({ assertions: [ASSERTION] });
    }
    if (url === SOURCES_URL) {
      return jsonResponse({ sources: [SOURCE] });
    }
    if (url === EVIDENCE_URL) {
      return jsonResponse({ evidence: [EVIDENCE] });
    }
    if (url === CITATION_URL) {
      return jsonResponse(CITATION);
    }
    throw new Error(`Неожиданный запрос: ${url}`);
  });
}

function renderPanel(role: Role = 'editor') {
  return render(
    <MemoryRouter>
      <AssertionsPanel treeId={TREE_ID} personId={PERSON_ID} role={role} />
    </MemoryRouter>,
  );
}

describe('AssertionsPanel', () => {
  it('показывает утверждение со статусом, версией и доказательством', async () => {
    stubAssertionsApi();
    renderPanel();

    expect(await screen.findByText('1868, Царское Село')).toBeInTheDocument();
    expect(screen.getByText('Подтверждено')).toBeInTheDocument();
    expect(screen.getByText('Рождение')).toBeInTheDocument();
    expect(screen.getByText('v2')).toBeInTheDocument();

    expect(await screen.findByText('Подтверждает')).toBeInTheDocument();
    expect(screen.getByText('с. 12 — «родился в 1868 году»')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Метрические книги' })).toHaveAttribute(
      'href',
      `/sources/${SOURCE_ID}`,
    );
  });

  it('создаёт утверждение через POST /trees/{treeId}/assertions', async () => {
    const created = {
      ...ASSERTION,
      id: 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
      predicate: 'death',
      value: { text: '1918, Екатеринбург' },
      displayText: '1918, Екатеринбург',
      status: 'unverified',
      version: 1,
    };
    const fetchMock = stubAssertionsApi((url, init) => {
      if (url === `/api/v1/trees/${TREE_ID}/assertions` && init?.method === 'POST') {
        return jsonResponse(created, 201);
      }
      return undefined;
    });
    renderPanel();

    await screen.findByText('1868, Царское Село');
    fireEvent.click(screen.getByRole('button', { name: 'Добавить утверждение' }));
    fireEvent.change(screen.getByLabelText('Предикат'), { target: { value: 'death' } });
    fireEvent.change(screen.getByLabelText('Значение'), {
      target: { value: '1918, Екатеринбург' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Сохранить утверждение' }));

    expect(
      await screen.findByRole('heading', { level: 3, name: 'Смерть' }),
    ).toBeInTheDocument();
    expect(screen.getByText('1918, Екатеринбург')).toBeInTheDocument();

    const post = fetchMock.mock.calls.find(
      ([input, init]) =>
        requestUrl(input) === `/api/v1/trees/${TREE_ID}/assertions` &&
        init?.method === 'POST',
    );
    expect(post).toBeDefined();
    expect(JSON.parse(String(post?.[1]?.body))).toMatchObject({
      subjectType: 'person',
      subjectId: PERSON_ID,
      predicate: 'death',
      displayText: '1918, Екатеринбург',
    });
  });

  it('не даёт исследователю закрывающие статусы утверждения', async () => {
    stubAssertionsApi();
    renderPanel('researcher');

    await screen.findByText('1868, Царское Село');
    fireEvent.click(screen.getByRole('button', { name: 'Добавить утверждение' }));

    const statusSelect = screen.getByLabelText('Статус');
    expect(
      within(statusSelect).queryByRole('option', { name: 'Подтверждено' }),
    ).toBeNull();
    expect(within(statusSelect).queryByRole('option', { name: 'Спорно' })).toBeNull();
    expect(within(statusSelect).queryByRole('option', { name: 'Опровергнуто' })).toBeNull();
    expect(within(statusSelect).getByRole('option', { name: 'Вероятно' })).toBeInTheDocument();
    expect(
      screen.getByText(/Статусы «Подтверждено», «Спорно» и «Опровергнуто»/),
    ).toBeInTheDocument();
  });
});
