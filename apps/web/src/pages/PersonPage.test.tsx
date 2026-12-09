import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { App } from '../App';
import { AuthProvider } from '../auth/AuthContext';
import { jsonResponse, requestUrl, stubFetch } from '../test/http';

const USER = {
  id: '22222222-2222-2222-2222-222222222222',
  email: 'anna@example.com',
  displayName: 'Анна',
  isPlatformAdmin: false,
  createdAt: '2026-12-09T00:00:00Z',
};

const PERSON_ID = '11111111-1111-1111-1111-111111111111';
const TREE_ID = '22222222-2222-2222-2222-222222222221';
const FATHER_ID = '33333333-3333-3333-3333-333333333333';
const CHILD_ID = '44444444-4444-4444-4444-444444444444';
const PARTNER_ID = '55555555-5555-5555-5555-555555555555';

const PERSON_DETAIL = {
  id: PERSON_ID,
  treeId: TREE_ID,
  sex: 'male',
  livingStatus: 'deceased',
  visibility: 'tree',
  birthDateId: null,
  deathDateId: null,
  notes: '',
  version: 1,
  createdAt: '2026-12-09T00:00:00Z',
  updatedAt: '2026-12-09T00:00:00Z',
  name: {
    id: '66666666-6666-6666-6666-666666666666',
    kind: 'birth',
    given: 'Николай',
    surname: 'Романов',
    patronymic: 'Александрович',
    preferred: true,
    fullText: 'романов николай александрович',
  },
  names: [
    {
      id: '66666666-6666-6666-6666-666666666666',
      kind: 'birth',
      given: 'Николай',
      surname: 'Романов',
      patronymic: 'Александрович',
      preferred: true,
      fullText: 'романов николай александрович',
    },
  ],
};

const EVENTS = {
  events: [
    {
      id: '77777777-7777-7777-7777-777777777777',
      treeId: TREE_ID,
      kind: 'birth',
      date: { raw: '1868', calendar: 'gregorian', precision: 'year', qualifier: 'exact' },
      placeText: 'Царское Село',
      version: 1,
    },
  ],
};

const GRAPH = {
  nodes: [
    {
      personId: PERSON_ID,
      display: 'Николай Романов',
      sex: 'male',
      birth: '1868-05-18',
      death: '1918-07-17',
    },
    {
      personId: FATHER_ID,
      display: 'Александр Романов',
      sex: 'male',
      birth: '1845-04-29',
      death: '1894-11-01',
    },
    {
      personId: CHILD_ID,
      display: 'Алексей Романов',
      sex: 'male',
      birth: '1904-08-12',
      death: '1918-07-17',
    },
    {
      personId: PARTNER_ID,
      display: 'Александра Романова',
      sex: 'female',
      birth: '1872-06-06',
      death: '1918-07-17',
    },
  ],
  edges: [
    { kind: 'parent-child', from: FATHER_ID, to: PERSON_ID },
    { kind: 'parent-child', from: PERSON_ID, to: CHILD_ID },
    { kind: 'partner', from: PERSON_ID, to: PARTNER_ID },
  ],
  truncated: false,
};

function renderPage() {
  return render(
    <MemoryRouter initialEntries={[`/persons/${PERSON_ID}`]}>
      <AuthProvider>
        <App />
      </AuthProvider>
    </MemoryRouter>,
  );
}

/** Базовый набор ответов карточки: персона, события и срез графа. */
function stubPersonApi(
  onRequest: (url: string) => Response | undefined,
) {
  return stubFetch((input) => {
    const url = requestUrl(input);
    if (url === '/api/v1/users/me') {
      return jsonResponse(USER);
    }
    const custom = onRequest(url);
    if (custom !== undefined) {
      return custom;
    }
    if (url === `/api/v1/persons/${PERSON_ID}`) {
      return jsonResponse(PERSON_DETAIL);
    }
    if (url === `/api/v1/persons/${PERSON_ID}/events`) {
      return jsonResponse(EVENTS);
    }
    if (url.startsWith(`/api/v1/trees/${TREE_ID}/graph?`)) {
      return jsonResponse(GRAPH);
    }
    throw new Error(`Неожиданный запрос: ${url}`);
  });
}

describe('PersonPage', () => {
  it('показывает имя, годы из графа, пол и живость', async () => {
    stubPersonApi(() => undefined);
    renderPage();

    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'Романов Николай Александрович',
      }),
    ).toBeInTheDocument();
    expect(screen.getByText('1868 — 1918')).toBeInTheDocument();
    expect(screen.getByText('Мужской')).toBeInTheDocument();
    expect(screen.getByText('Умерший')).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'В дерево' }),
    ).toHaveAttribute('href', `/trees/${TREE_ID}/tree?centerPersonId=${PERSON_ID}`);
  });

  it('строит хронологию из /persons/{id}/events', async () => {
    stubPersonApi(() => undefined);
    renderPage();

    expect(
      await screen.findByRole('heading', { level: 3, name: 'Рождение' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Царское Село')).toBeInTheDocument();
    expect(screen.getByText('1868')).toBeInTheDocument();
  });

  it('показывает близких родственников из графа', async () => {
    stubPersonApi(() => undefined);
    renderPage();

    expect(await screen.findByText('Родители')).toBeInTheDocument();
    expect(screen.getByText('Дети')).toBeInTheDocument();
    expect(screen.getByText('Партнёры')).toBeInTheDocument();

    expect(
      screen.getByRole('link', { name: /Александр Романов/ }),
    ).toHaveAttribute('href', `/persons/${FATHER_ID}`);
    expect(
      screen.getByRole('link', { name: /Алексей Романов/ }),
    ).toHaveAttribute('href', `/persons/${CHILD_ID}`);
    expect(
      screen.getByRole('link', { name: /Александра Романова/ }),
    ).toHaveAttribute('href', `/persons/${PARTNER_ID}`);
  });

  it('показывает ошибку, если карточка не загрузилась', async () => {
    stubPersonApi((url) => {
      if (url === `/api/v1/persons/${PERSON_ID}`) {
        return jsonResponse(
          { error: { code: 'internal_error', message: 'внутренняя ошибка сервера' } },
          500,
        );
      }
      return undefined;
    });
    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'внутренняя ошибка сервера',
    );
    expect(screen.getByRole('button', { name: 'Повторить' })).toBeInTheDocument();
  });

  it('добавляет событие через POST /trees/{treeId}/events', async () => {
    const fetchMock = stubPersonApi((url) => {
      if (url === `/api/v1/trees/${TREE_ID}/events`) {
        return jsonResponse(
          {
            id: '88888888-8888-8888-8888-888888888888',
            treeId: TREE_ID,
            kind: 'marriage',
            date: {
              raw: '1894',
              calendar: 'gregorian',
              precision: 'year',
              qualifier: 'exact',
            },
            placeText: 'Петербург',
            version: 1,
          },
          201,
        );
      }
      return undefined;
    });
    renderPage();

    await screen.findByRole('heading', {
      level: 1,
      name: 'Романов Николай Александрович',
    });
    fireEvent.click(screen.getByRole('button', { name: 'Добавить событие' }));

    fireEvent.change(screen.getByLabelText('Тип события'), {
      target: { value: 'marriage' },
    });
    fireEvent.change(screen.getByLabelText('Дата'), {
      target: { value: '1894' },
    });
    fireEvent.change(screen.getByLabelText('Точность'), {
      target: { value: 'year' },
    });
    fireEvent.change(screen.getByLabelText('Место'), {
      target: { value: 'Петербург' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Сохранить событие' }));

    expect(
      await screen.findByRole('heading', { level: 3, name: 'Брак' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Петербург')).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      `/api/v1/trees/${TREE_ID}/events`,
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({
          kind: 'marriage',
          date: { raw: '1894', precision: 'year' },
          placeText: 'Петербург',
          participants: [{ personId: PERSON_ID, role: 'subject' }],
        }),
      }),
    );
  });
});
