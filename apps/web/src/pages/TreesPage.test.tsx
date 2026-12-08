import { render, screen } from '@testing-library/react';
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

const TREES = [
  {
    id: '11111111-1111-1111-1111-111111111111',
    name: 'Романовы',
    ownerUserId: USER.id,
    visibility: 'private' as const,
  },
  {
    id: '33333333-3333-3333-3333-333333333333',
    name: 'Волковы',
    ownerUserId: USER.id,
    visibility: 'public' as const,
  },
];

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <AuthProvider>
        <App />
      </AuthProvider>
    </MemoryRouter>,
  );
}

describe('TreesPage', () => {
  it('рендерит список деревьев по ответу API', async () => {
    stubFetch((input) => {
      const url = requestUrl(input);
      if (url === '/api/v1/users/me') {
        return jsonResponse(USER);
      }
      if (url === '/api/v1/trees') {
        return jsonResponse({ trees: TREES });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderAt('/trees');

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Мои деревья' }),
    ).toBeInTheDocument();
    expect(await screen.findByText('Романовы')).toBeInTheDocument();
    expect(screen.getByText('Волковы')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Создать дерево' })).toBeInTheDocument();
  });
});
