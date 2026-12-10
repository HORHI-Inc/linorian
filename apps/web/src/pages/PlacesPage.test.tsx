import { render, screen, within } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { jsonResponse, requestUrl, stubFetch } from '../test/http';
import { PlacesPage } from './PlacesPage';

const TREE_ID = '22222222-2222-2222-2222-222222222221';
const COUNTRY_ID = '11111111-1111-1111-1111-111111111111';
const CITY_ID = '22222222-2222-2222-2222-222222222222';

const PLACES = [
  {
    id: COUNTRY_ID,
    treeId: TREE_ID,
    parentId: null,
    kind: 'country',
    latitude: null,
    longitude: null,
    coordSource: '',
    license: '',
    notes: '',
    version: 1,
  },
  {
    id: CITY_ID,
    treeId: TREE_ID,
    parentId: COUNTRY_ID,
    kind: 'city',
    latitude: 59.939,
    longitude: 30.315,
    coordSource: 'manual',
    license: '',
    notes: '',
    version: 1,
  },
];

const COUNTRY_NAME = {
  id: '99999999-9999-9999-9999-999999999999',
  treeId: TREE_ID,
  placeId: COUNTRY_ID,
  name: 'Российская империя',
  language: 'ru',
  transliteration: '',
  periodStart: 1721,
  periodEnd: 1917,
  preferred: true,
};

const CITY_NAME = {
  id: '88888888-8888-8888-8888-888888888888',
  treeId: TREE_ID,
  placeId: CITY_ID,
  name: 'Санкт-Петербург',
  language: 'ru',
  transliteration: 'Sankt-Peterburg',
  periodStart: 1703,
  periodEnd: 1914,
  preferred: true,
};

const PLACES_URL = `/api/v1/trees/${TREE_ID}/places`;
const MAP_URL = `/api/v1/trees/${TREE_ID}/map`;

function renderPage() {
  return render(
    <MemoryRouter initialEntries={[`/trees/${TREE_ID}/places`]}>
      <Routes>
        <Route path="/trees/:treeId/places" element={<PlacesPage />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe('PlacesPage', () => {
  it('показывает места с названиями и точки карты со ссылками', async () => {
    stubFetch((input) => {
      const url = requestUrl(input);
      if (url === PLACES_URL) {
        return jsonResponse({ places: PLACES });
      }
      if (url === `/api/v1/places/${COUNTRY_ID}/names`) {
        return jsonResponse({ names: [COUNTRY_NAME] });
      }
      if (url === `/api/v1/places/${CITY_ID}/names`) {
        return jsonResponse({ names: [CITY_NAME] });
      }
      if (url === MAP_URL) {
        return jsonResponse({
          points: [
            {
              id: CITY_ID,
              display: 'Санкт-Петербург',
              kind: 'city',
              latitude: 59.939,
              longitude: 30.315,
            },
          ],
        });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    expect(await screen.findByRole('heading', { level: 1, name: 'Места' })).toBeInTheDocument();

    const list = screen.getByRole('region', { name: 'Список мест' });
    const cityLink = await within(list).findByRole('link', { name: /Санкт-Петербург/ });
    expect(cityLink).toHaveAttribute('href', `/places/${CITY_ID}`);
    expect(within(list).getByText('Российская империя')).toBeInTheDocument();
    expect(within(list).getByText('Город')).toBeInTheDocument();

    const map = screen.getByRole('region', { name: 'Карта мест' });
    expect(
      await within(map).findByText(/Карта недоступна в этом окружении/),
    ).toBeInTheDocument();
    expect(within(map).getByRole('link', { name: /Санкт-Петербург/ })).toHaveAttribute(
      'href',
      `/places/${CITY_ID}`,
    );
    expect(
      within(map).getByRole('link', { name: '© OpenStreetMap contributors' }),
    ).toHaveAttribute('href', 'https://www.openstreetmap.org/copyright');
  });
});
