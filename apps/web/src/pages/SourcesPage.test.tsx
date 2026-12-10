import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { jsonResponse, requestUrl, stubFetch } from '../test/http';
import { SourcesPage } from './SourcesPage';

const TREE_ID = '22222222-2222-2222-2222-222222222221';

const SOURCE = {
  id: '11111111-1111-1111-1111-111111111111',
  treeId: TREE_ID,
  repositoryId: null,
  kind: 'book',
  title: 'Метрические книги Николаевского собора',
  author: 'Иван Петров',
  publication: '',
  year: 1868,
  url: '',
  archiveReference: 'Ф. 19, оп. 1, д. 42',
  license: '',
  accessTerms: '',
  notes: '',
  version: 1,
};

const REPOSITORY = {
  id: '33333333-3333-3333-3333-333333333333',
  treeId: TREE_ID,
  parentId: null,
  kind: 'archive',
  name: 'ЦГИА',
  referenceCode: 'Ф. 19',
  placeId: null,
  notes: '',
};

const SOURCES_URL = `/api/v1/trees/${TREE_ID}/sources`;
const REPOSITORIES_URL = `/api/v1/trees/${TREE_ID}/repositories`;

function renderPage() {
  return render(
    <MemoryRouter initialEntries={[`/trees/${TREE_ID}/sources`]}>
      <Routes>
        <Route path="/trees/:treeId/sources" element={<SourcesPage />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe('SourcesPage', () => {
  it('показывает список источников с видом, годом и шифром', async () => {
    stubFetch((input) => {
      const url = requestUrl(input);
      if (url === SOURCES_URL) {
        return jsonResponse({ sources: [SOURCE] });
      }
      if (url === REPOSITORIES_URL) {
        return jsonResponse({ repositories: [REPOSITORY] });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Источники' }),
    ).toBeInTheDocument();
    const link = await screen.findByRole('link', {
      name: /Метрические книги Николаевского собора/,
    });
    expect(link).toHaveAttribute('href', `/sources/${SOURCE.id}`);
    expect(screen.getByText('Книга')).toBeInTheDocument();
    expect(screen.getByText('1868')).toBeInTheDocument();
    expect(screen.getByText('Ф. 19, оп. 1, д. 42')).toBeInTheDocument();
  });

  it('создаёт источник через POST /trees/{treeId}/sources', async () => {
    const created = {
      ...SOURCE,
      id: '44444444-4444-4444-4444-444444444444',
      kind: 'record',
      title: 'Свидетельство о рождении',
      year: 1910,
      archiveReference: '',
    };
    const fetchMock = stubFetch((input, init) => {
      const url = requestUrl(input);
      if (url === SOURCES_URL) {
        if (init?.method === 'POST') {
          return jsonResponse(created, 201);
        }
        return jsonResponse({ sources: [] });
      }
      if (url === REPOSITORIES_URL) {
        return jsonResponse({ repositories: [] });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    expect(await screen.findByText('Источников пока нет')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Добавить источник' }));
    fireEvent.change(screen.getByLabelText('Название источника'), {
      target: { value: 'Свидетельство о рождении' },
    });
    fireEvent.change(screen.getByLabelText('Вид источника'), {
      target: { value: 'record' },
    });
    fireEvent.change(screen.getByLabelText('Год'), { target: { value: '1910' } });
    fireEvent.click(screen.getByRole('button', { name: 'Создать источник' }));

    expect(await screen.findByText('Свидетельство о рождении')).toBeInTheDocument();

    const post = fetchMock.mock.calls.find(
      ([input, init]) => requestUrl(input) === SOURCES_URL && init?.method === 'POST',
    );
    expect(post).toBeDefined();
    expect(JSON.parse(String(post?.[1]?.body))).toMatchObject({
      title: 'Свидетельство о рождении',
      kind: 'record',
      year: 1910,
    });
  });

  it('показывает ошибку загрузки и повторяет запрос', async () => {
    let failed = false;
    stubFetch((input) => {
      const url = requestUrl(input);
      if (url === SOURCES_URL) {
        if (!failed) {
          failed = true;
          return jsonResponse(
            { error: { code: 'internal_error', message: 'хранилище недоступно' } },
            500,
          );
        }
        return jsonResponse({ sources: [SOURCE] });
      }
      if (url === REPOSITORIES_URL) {
        return jsonResponse({ repositories: [] });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('хранилище недоступно');
    fireEvent.click(screen.getByRole('button', { name: 'Повторить' }));

    expect(await screen.findByText(SOURCE.title)).toBeInTheDocument();
  });
});
