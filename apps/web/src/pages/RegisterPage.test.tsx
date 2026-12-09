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

function renderRegister() {
  return render(
    <MemoryRouter initialEntries={['/register']}>
      <AuthProvider>
        <App />
      </AuthProvider>
    </MemoryRouter>,
  );
}

function fillForm() {
  fireEvent.change(screen.getByLabelText('Электронная почта'), {
    target: { value: 'anna@example.com' },
  });
  fireEvent.change(screen.getByLabelText('Пароль'), {
    target: { value: 'very-secret-password' },
  });
  fireEvent.change(screen.getByLabelText('Ваше имя'), {
    target: { value: 'Анна' },
  });
}

describe('RegisterPage', () => {
  it('регистрирует, входит и ведёт в деревья', async () => {
    const fetchMock = stubFetch((input) => {
      const url = requestUrl(input);
      if (url === '/api/v1/users/me') {
        return jsonResponse(
          { error: { code: 'unauthorized', message: 'требуется вход' } },
          401,
        );
      }
      if (url === '/api/v1/auth/register') {
        return jsonResponse(USER, 201);
      }
      if (url === '/api/v1/auth/login') {
        return jsonResponse(USER);
      }
      if (url === '/api/v1/trees') {
        return jsonResponse({ trees: [] });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderRegister();

    await screen.findByRole('heading', { level: 1, name: 'Создать учётную запись' });
    fillForm();
    fireEvent.click(screen.getByRole('button', { name: 'Зарегистрироваться' }));

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Мои деревья' }),
    ).toBeInTheDocument();

    const registerCall = fetchMock.mock.calls.find(
      (call) => requestUrl(call[0]) === '/api/v1/auth/register',
    );
    expect(registerCall).toBeDefined();
    expect(JSON.parse(String(registerCall?.[1]?.body))).toEqual({
      email: 'anna@example.com',
      password: 'very-secret-password',
      displayName: 'Анна',
    });
  });

  it('показывает ошибку при занятом email', async () => {
    stubFetch((input) => {
      const url = requestUrl(input);
      if (url === '/api/v1/users/me') {
        return jsonResponse(
          { error: { code: 'unauthorized', message: 'требуется вход' } },
          401,
        );
      }
      if (url === '/api/v1/auth/register') {
        return jsonResponse(
          { error: { code: 'email_taken', message: 'email уже занят' } },
          409,
        );
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderRegister();

    await screen.findByRole('heading', { level: 1, name: 'Создать учётную запись' });
    fillForm();
    fireEvent.click(screen.getByRole('button', { name: 'Зарегистрироваться' }));

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Этот email уже зарегистрирован',
    );
  });
});
