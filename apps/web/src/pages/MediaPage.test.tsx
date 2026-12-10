import { fireEvent, render, screen, within } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { jsonResponse, requestUrl, stubFetch } from '../test/http';
import { MediaPage } from './MediaPage';

const TREE_ID = '22222222-2222-2222-2222-222222222221';
const SOURCE_ID = '55555555-5555-5555-5555-555555555555';
const MEDIA_ID = '66666666-6666-6666-6666-666666666666';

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

const SHA256 = 'abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890';

const MEDIA = {
  id: MEDIA_ID,
  treeId: TREE_ID,
  kind: 'photo',
  originalName: 'scan.jpg',
  mime: 'image/jpeg',
  sizeBytes: 2048,
  sha256: SHA256,
  width: 640,
  height: 480,
  caption: 'Семейный снимок',
  sourceId: SOURCE_ID,
  uploadedBy: null,
};

const MEDIA_URL = `/api/v1/trees/${TREE_ID}/media`;
const SOURCES_URL = `/api/v1/trees/${TREE_ID}/sources`;

function renderPage() {
  return render(
    <MemoryRouter initialEntries={[`/trees/${TREE_ID}/media`]}>
      <Routes>
        <Route path="/trees/:treeId/media" element={<MediaPage />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe('MediaPage', () => {
  it('показывает галерею, размер, SHA-256 и связь с источником', async () => {
    stubFetch((input) => {
      const url = requestUrl(input);
      if (url === MEDIA_URL) {
        return jsonResponse({ media: [MEDIA] });
      }
      if (url === SOURCES_URL) {
        return jsonResponse({ sources: [SOURCE] });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Документы и фотографии' }),
    ).toBeInTheDocument();
    expect(await screen.findByText('Семейный снимок')).toBeInTheDocument();

    const gallery = screen.getByRole('region', { name: 'Галерея' });
    expect(within(gallery).getByText('Фотография')).toBeInTheDocument();
    expect(within(gallery).getByText(/2 КБ/)).toBeInTheDocument();
    expect(within(gallery).getByText('SHA-256: abcdef123456…')).toBeInTheDocument();
    expect(
      within(gallery).getByRole('link', { name: 'Метрические книги' }),
    ).toHaveAttribute('href', `/sources/${SOURCE_ID}`);
    expect(within(gallery).getByRole('link', { name: 'Оригинал' })).toHaveAttribute(
      'href',
      `/api/v1/media/${MEDIA_ID}/content`,
    );
  });

  it('загружает файл через POST multipart и показывает его в галерее', async () => {
    const created = {
      ...MEDIA,
      id: '77777777-7777-7777-7777-777777777777',
      caption: 'Снимок 1900 года',
      sha256: 'deadbeefdeadbeef'.padEnd(64, '0'),
      sizeBytes: 1024,
    };
    const fetchMock = stubFetch((input, init) => {
      const url = requestUrl(input);
      if (url === MEDIA_URL) {
        if (init?.method === 'POST') {
          return jsonResponse(created, 201);
        }
        return jsonResponse({ media: [] });
      }
      if (url === SOURCES_URL) {
        return jsonResponse({ sources: [SOURCE] });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    expect(await screen.findByText('Документов пока нет')).toBeInTheDocument();

    const file = new File(['scan'], 'scan.jpg', { type: 'image/jpeg' });
    const input = screen.getByLabelText('Файл');
    Object.defineProperty(input, 'files', {
      configurable: true,
      value: { 0: file, length: 1, item: () => file },
    });
    fireEvent.change(input);
    expect(screen.getByText('Выбран файл: scan.jpg')).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Подпись'), {
      target: { value: 'Снимок 1900 года' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Загрузить файл' }));

    expect(await screen.findByText('Снимок 1900 года')).toBeInTheDocument();
    expect(await screen.findByText('Файл загружен.')).toBeInTheDocument();

    const post = fetchMock.mock.calls.find(
      ([request, init]) => requestUrl(request) === MEDIA_URL && init?.method === 'POST',
    );
    expect(post).toBeDefined();
    const body = post?.[1]?.body;
    expect(body).toBeInstanceOf(FormData);
    expect((body as FormData).get('file')).toBeInstanceOf(File);
    expect((body as FormData).get('caption')).toBe('Снимок 1900 года');
  });
});
