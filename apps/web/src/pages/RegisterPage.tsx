import { useState, type FormEvent } from 'react';
import { Link, Navigate, useNavigate } from 'react-router-dom';
import { ApiError, register } from '../api/client';
import { useAuth } from '../auth/AuthContext';
import { humanErrorMessage } from '../lib/errors';

const MIN_PASSWORD_LENGTH = 10;

/**
 * Регистрация учётной записи: email, пароль и отображаемое имя.
 *
 * `POST /auth/register` сессию не открывает, поэтому после успешной
 * регистрации экран сразу входит тем же паролем и ведёт в «Мои деревья».
 */
export function RegisterPage() {
  const { user, login } = useAuth();
  const navigate = useNavigate();
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  if (user !== null) {
    return <Navigate to="/trees" replace />;
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmedEmail = email.trim();
    const trimmedName = displayName.trim();

    if (trimmedEmail === '' || !trimmedEmail.includes('@')) {
      setError('Введите корректный email.');
      return;
    }
    if (password.length < MIN_PASSWORD_LENGTH) {
      setError(`Пароль должен быть не короче ${MIN_PASSWORD_LENGTH} символов.`);
      return;
    }
    if (trimmedName === '') {
      setError('Введите имя — оно будет видно в шапке.');
      return;
    }

    setSubmitting(true);
    setError(null);
    try {
      await register(trimmedEmail, password, trimmedName);
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 409) {
        setError('Этот email уже зарегистрирован. Войдите или используйте другой.');
      } else {
        setError(humanErrorMessage(cause, 'Не удалось создать учётную запись.'));
      }
      setSubmitting(false);
      return;
    }

    try {
      await login(trimmedEmail, password);
      navigate('/trees', { replace: true });
    } catch (cause) {
      setError(
        humanErrorMessage(
          cause,
          'Учётная запись создана, но войти не удалось. Войдите вручную.',
        ),
      );
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="auth-layout">
      <section className="auth-brand" aria-label="О платформе LINORIAN">
        <p className="eyebrow">Открытая платформа</p>
        <p className="auth-brand-name">LINORIAN</p>
        <p className="auth-brand-tagline">Family &amp; Lineage</p>
        <p className="auth-brand-text">
          Соберите персоны, связи и события в одно дерево. Доступ к данным
          остаётся у семьи и участников дерева.
        </p>
        <p className="auth-brand-motto">Evidence before assumptions.</p>
      </section>

      <section className="auth-panel">
        <div className="auth-card">
          <p className="eyebrow">Регистрация</p>
          <h1>Создать учётную запись</h1>
          <p className="page-lead">
            Пара минут — и можно завести первое дерево и добавить в него
            персону.
          </p>

          <form className="form" noValidate onSubmit={(event) => void handleSubmit(event)}>
            <label className="field">
              <span className="field-label">Электронная почта</span>
              <input
                type="email"
                name="email"
                autoComplete="email"
                value={email}
                onChange={(event) => setEmail(event.target.value)}
                placeholder="name@example.com"
              />
            </label>

            <label className="field">
              <span className="field-label">Пароль</span>
              <input
                type="password"
                name="password"
                autoComplete="new-password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                placeholder={`Не короче ${MIN_PASSWORD_LENGTH} символов`}
              />
            </label>

            <label className="field">
              <span className="field-label">Ваше имя</span>
              <input
                type="text"
                name="displayName"
                autoComplete="name"
                value={displayName}
                onChange={(event) => setDisplayName(event.target.value)}
                placeholder="Как к вам обращаться"
              />
            </label>

            {error !== null && (
              <p className="alert alert--error" role="alert">
                {error}
              </p>
            )}

            <button className="button button--primary button--block" type="submit" disabled={submitting}>
              {submitting ? 'Создаём…' : 'Зарегистрироваться'}
            </button>
          </form>

          <p className="form-hint">
            Уже есть учётная запись? <Link to="/login">Войти</Link>
          </p>
        </div>
      </section>
    </div>
  );
}
