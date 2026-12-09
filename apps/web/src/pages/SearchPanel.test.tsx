import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { jsonResponse, requestUrl, stubFetch } from '../test/http';
import { SearchPanel } from './SearchPanel';

const HITS = {
  hits: [
    {
      personId: '11111111-1111-1111-1111-111111111111',
      nameId: '22222222-2222-2222-2222-222222222222',
      display: 'Пётр Романов',
      surname: 'Романов',
      given: 'Пётр',
      patronymic: 'Алексеевич',
      score: 0.9,
    },
    {
      personId: '33333333-3333-3333-3333-333333333333',
      nameId: '44444444-4444-4444-4444-444444444444',
      display: 'Анна Романова',
      surname: 'Романова',
      given: 'Анна',
      patronymic: '',
      score: 0.7,
    },
  ],
};

describe('SearchPanel', () => {
  it('ищет по дереву и показывает ссылки на карточки', async () => {
    const fetchMock = stubFetch((input) => {
      const url = requestUrl(input);
      if (url.startsWith('/api/v1/trees/tree-1/search?')) {
        return jsonResponse(HITS);
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    render(
      <MemoryRouter>
        <SearchPanel treeId="tree-1" />
      </MemoryRouter>,
    );

    fireEvent.change(
      screen.getByRole('searchbox', { name: 'Поиск по дереву' }),
      {
        target: { value: 'Романов' },
      },
    );
    fireEvent.click(screen.getByRole('button', { name: 'Найти' }));

    expect(
      await screen.findByRole('link', { name: /Пётр Романов/ }),
    ).toHaveAttribute(
      'href',
      '/persons/11111111-1111-1111-1111-111111111111',
    );
    expect(
      screen.getByRole('link', { name: /Анна Романова/ }),
    ).toHaveAttribute(
      'href',
      '/persons/33333333-3333-3333-3333-333333333333',
    );
    expect(screen.getByText('Найдено: 2')).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      expect.stringContaining('/api/v1/trees/tree-1/search?q='),
      expect.objectContaining({ credentials: 'include' }),
    );
  });
});
