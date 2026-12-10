import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { jsonResponse, requestUrl, stubFetch } from '../test/http';
import { PlacePage } from './PlacePage';

const TREE_ID = '22222222-2222-2222-2222-222222222221';
const PLACE_ID = '11111111-1111-1111-1111-111111111111';

const PLACE = {
  id: PLACE_ID,
  treeId: TREE_ID,
  parentId: null,
  kind: 'city',
  latitude: 59.939,
  longitude: 30.315,
  coordSource: 'manual',
  license: '',
  notes: 'Основан в 1703 году.',
  version: 1,
  names: [
    {
      id: 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
      treeId: TREE_ID,
      placeId: PLACE_ID,
      name: 'Санкт-Петербург',
      language: 'ru',
      transliteration: 'Sankt-Peterburg',
      periodStart: 1703,
      periodEnd: 1914,
      preferred: true,
    },
    {
      id: 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
      treeId: TREE_ID,
      placeId: PLACE_ID,
      name: 'Петроград',
      language: 'ru',
      transliteration: '',
      periodStart: 1914,
      periodEnd: 1924,
      preferred: false,
    },
  ],
};

const PLACE_URL = `/api/v1/places/${PLACE_ID}`;

function renderPage() {
  return render(
    <MemoryRouter initialEntries={[`/places/${PLACE_ID}`]}>
      <Routes>
        <Route path="/places/:placeId" element={<PlacePage />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe('PlacePage', () => {
  it('показывает исторические названия, периоды и координаты', async () => {
    stubFetch((input) => {
      const url = requestUrl(input);
      if (url === PLACE_URL) {
        return jsonResponse(PLACE);
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Санкт-Петербург' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Санкт-Петербург (1703–1914)')).toBeInTheDocument();
    expect(screen.getByText('Петроград (1914–1924)')).toBeInTheDocument();
    expect(screen.getByText('Основное')).toBeInTheDocument();
    expect(screen.getByText('59.93900, 30.31500')).toBeInTheDocument();
    expect(screen.getByText('Введено вручную')).toBeInTheDocument();
  });

  it('добавляет историческое название через POST /places/{id}/names', async () => {
    const created = {
      id: 'cccccccc-cccc-cccc-cccc-cccccccccccc',
      treeId: TREE_ID,
      placeId: PLACE_ID,
      name: 'Ленинград',
      language: 'ru',
      transliteration: '',
      periodStart: 1924,
      periodEnd: 1991,
      preferred: false,
    };
    const fetchMock = stubFetch((input, init) => {
      const url = requestUrl(input);
      if (url === PLACE_URL && init?.method !== 'POST') {
        return jsonResponse(PLACE);
      }
      if (url === `/api/v1/places/${PLACE_ID}/names`) {
        return jsonResponse(created, 201);
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    await screen.findByRole('heading', { level: 1, name: 'Санкт-Петербург' });
    fireEvent.click(screen.getByRole('button', { name: 'Добавить название' }));
    fireEvent.change(screen.getByLabelText('Название'), { target: { value: 'Ленинград' } });
    fireEvent.change(screen.getByLabelText('Начало периода'), { target: { value: '1924' } });
    fireEvent.change(screen.getByLabelText('Конец периода'), { target: { value: '1991' } });
    fireEvent.click(screen.getByRole('button', { name: 'Сохранить название' }));

    expect(await screen.findByText('Ленинград (1924–1991)')).toBeInTheDocument();

    const post = fetchMock.mock.calls.find(
      ([input, init]) =>
        requestUrl(input) === `/api/v1/places/${PLACE_ID}/names` && init?.method === 'POST',
    );
    expect(post).toBeDefined();
    expect(JSON.parse(String(post?.[1]?.body))).toMatchObject({
      name: 'Ленинград',
      language: 'ru',
      periodStart: 1924,
      periodEnd: 1991,
      preferred: false,
    });
  });
});
