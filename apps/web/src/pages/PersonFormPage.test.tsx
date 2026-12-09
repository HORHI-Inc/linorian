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

const TREE_ID = '11111111-1111-1111-1111-111111111111';
const NEW_PERSON_ID = '99999999-9999-9999-9999-999999999999';

const CREATED_PERSON = {
  id: NEW_PERSON_ID,
  treeId: TREE_ID,
  sex: 'female',
  livingStatus: 'living',
  visibility: 'tree',
  birthDateId: null,
  deathDateId: null,
  notes: '',
  version: 1,
  createdAt: '2026-12-09T00:00:00Z',
  updatedAt: '2026-12-09T00:00:00Z',
};

const PERSON_DETAIL = {
  ...CREATED_PERSON,
  name: {
    id: 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
    kind: 'birth',
    given: 'Анна',
    surname: 'Волкова',
    patronymic: '',
    preferred: true,
    fullText: 'волкова анна',
  },
  names: [
    {
      id: 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
      kind: 'birth',
      given: 'Анна',
      surname: 'Волкова',
      patronymic: '',
      preferred: true,
      fullText: 'волкова анна',
    },
  ],
};

function renderForm() {
  return render(
    <MemoryRouter initialEntries={[`/trees/${TREE_ID}/persons/new`]}>
      <AuthProvider>
        <App />
      </AuthProvider>
    </MemoryRouter>,
  );
}

function stubFormApi(onPost: () => Response) {
  return stubFetch((input) => {
    const url = requestUrl(input);
    if (url === '/api/v1/users/me') {
      return jsonResponse(USER);
    }
    if (url === `/api/v1/trees/${TREE_ID}/persons`) {
      return onPost();
    }
    if (url === `/api/v1/persons/${NEW_PERSON_ID}`) {
      return jsonResponse(PERSON_DETAIL);
    }
    if (url === `/api/v1/persons/${NEW_PERSON_ID}/events`) {
      return jsonResponse({ events: [] });
    }
    if (url.startsWith(`/api/v1/trees/${TREE_ID}/graph?`)) {
      return jsonResponse({
        nodes: [
          {
            personId: NEW_PERSON_ID,
            display: 'Анна Волкова',
            sex: 'female',
            birth: null,
            death: null,
          },
        ],
        edges: [],
        truncated: false,
      });
    }
    throw new Error(`Неожиданный запрос: ${url}`);
  });
}

describe('PersonFormPage', () => {
  it('не отправляет пустую форму и показывает подсказку', async () => {
    stubFormApi(() => jsonResponse(CREATED_PERSON, 201));
    renderForm();

    await screen.findByRole('heading', { level: 1, name: 'Новая персона' });
    fireEvent.click(screen.getByRole('button', { name: 'Создать персону' }));

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Введите имя или фамилию.',
    );
  });

  it('создаёт персону и переходит на её карточку', async () => {
    const fetchMock = stubFormApi(() => jsonResponse(CREATED_PERSON, 201));
    renderForm();

    await screen.findByRole('heading', { level: 1, name: 'Новая персона' });
    fireEvent.change(screen.getByLabelText('Имя'), {
      target: { value: 'Анна' },
    });
    fireEvent.change(screen.getByLabelText('Фамилия'), {
      target: { value: 'Волкова' },
    });
    fireEvent.change(screen.getByLabelText('Пол'), {
      target: { value: 'female' },
    });
    fireEvent.change(screen.getByLabelText('Статус жизни'), {
      target: { value: 'living' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Создать персону' }));

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Волкова Анна' }),
    ).toBeInTheDocument();

    const postCall = fetchMock.mock.calls.find((call) => {
      const url = requestUrl(call[0]);
      const init = call[1];
      return url === `/api/v1/trees/${TREE_ID}/persons` && init?.method === 'POST';
    });
    expect(postCall).toBeDefined();
    expect(JSON.parse(String(postCall?.[1]?.body))).toEqual({
      name: {
        given: 'Анна',
        surname: 'Волкова',
        patronymic: '',
        kind: 'birth',
      },
      sex: 'female',
      livingStatus: 'living',
    });
  });
});
