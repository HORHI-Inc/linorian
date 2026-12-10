import { render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { jsonResponse, requestUrl, stubFetch } from '../test/http';
import { MapView } from './MapView';

const TREE_ID = '22222222-2222-2222-2222-222222222221';
const CITY_ID = '11111111-1111-1111-1111-111111111111';
const VILLAGE_ID = '33333333-3333-3333-3333-333333333333';

const MAP_URL = `/api/v1/trees/${TREE_ID}/map`;

function renderMap() {
  return render(
    <MemoryRouter>
      <MapView treeId={TREE_ID} />
    </MemoryRouter>,
  );
}

describe('MapView', () => {
  it('в окружении без WebGL показывает список маркеров со ссылками и attribution OSM', async () => {
    stubFetch((input) => {
      const url = requestUrl(input);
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
            {
              id: VILLAGE_ID,
              display: 'Царское Село',
              kind: 'town',
              latitude: 59.723,
              longitude: 30.415,
            },
          ],
        });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderMap();

    expect(
      await screen.findByRole('heading', { level: 2, name: 'Карта мест' }),
    ).toBeInTheDocument();
    expect(
      await screen.findByText('Карта недоступна в этом окружении — показан список мест.'),
    ).toBeInTheDocument();

    const map = screen.getByRole('region', { name: 'Карта мест' });
    expect(within(map).getByRole('link', { name: /Санкт-Петербург/ })).toHaveAttribute(
      'href',
      `/places/${CITY_ID}`,
    );
    expect(within(map).getByRole('link', { name: /Царское Село/ })).toHaveAttribute(
      'href',
      `/places/${VILLAGE_ID}`,
    );
    expect(within(map).getByText('Городок')).toBeInTheDocument();
    expect(
      within(map).getByRole('link', { name: '© OpenStreetMap contributors' }),
    ).toHaveAttribute('href', 'https://www.openstreetmap.org/copyright');

    // В jsdom WebGL нет: холст карты не создаётся.
    expect(document.querySelector('.map-canvas')).toBeNull();
  });
});
