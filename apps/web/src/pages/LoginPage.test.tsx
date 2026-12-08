import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { App } from '../App';
import { AuthProvider } from '../auth/AuthContext';
import { jsonResponse, requestUrl, stubFetch } from '../test/http';

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <AuthProvider>
        <App />
      </AuthProvider>
    </MemoryRouter>,
  );
}

describe('LoginPage', () => {
  it('показывает ошибку при 401 от /auth/login', async () => {
    stubFetch((input) => {
      const url = requestUrl(input);
      if (url === '/api/v1/users/me') {
        return jsonResponse(
          { error: { code: 'unauthorized', message: 'требуется вход' } },
          401,
        );
      }
      if (url === '/api/v1/auth/login') {
        return jsonResponse(
          {
            error: {
              code: 'invalid_credentials',
              message: 'неверная пара email/пароль',
            },
          },
          401,
        );
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderAt('/login');

    fireEvent.change(screen.getByLabelText('Электронная почта'), {
      target: { value: 'anna@example.com' },
    });
    fireEvent.change(screen.getByLabelText('Пароль'), {
      target: { value: 'secret-password' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Войти' }));

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Неверный email или пароль.',
    );
  });
});
