import { useState, type FormEvent } from 'react';
import { Navigate, useNavigate } from 'react-router-dom';
import { ApiError } from '../api/client';
import { useAuth } from '../auth/AuthContext';

/** Экран входа: email и пароль, ошибки и переход к деревьям. */
export function LoginPage() {
  const { user, login, error: sessionError } = useAuth();
  const navigate = useNavigate();
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  if (user !== null) {
    return <Navigate to="/trees" replace />;
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      await login(email.trim(), password);
      navigate('/trees', { replace: true });
    } catch (cause) {
      if (cause instanceof ApiError) {
        setError(
          cause.status === 401 ? 'Неверный email или пароль.' : cause.message,
        );
      } else {
        setError('Не удалось войти. Повторите попытку.');
      }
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
          Генеалогическая платформа, где персоны, связи, события и источники
          собраны в одну доказательную базу знаний.
        </p>
        <p className="auth-brand-motto">Evidence before assumptions.</p>
      </section>

      <section className="auth-panel">
        <div className="auth-card">
          <p className="eyebrow">Вход</p>
          <h1>С возвращением</h1>
          <p className="page-lead">
            Войдите, чтобы открыть свои деревья и продолжить исследование.
          </p>

          {sessionError !== null && (
            <p className="alert alert--warning" role="alert">
              {sessionError}
            </p>
          )}

          <form className="form" onSubmit={handleSubmit}>
            <label className="field">
              <span className="field-label">Электронная почта</span>
              <input
                type="email"
                name="email"
                autoComplete="email"
                value={email}
                onChange={(event) => setEmail(event.target.value)}
                placeholder="name@example.com"
                required
              />
            </label>

            <label className="field">
              <span className="field-label">Пароль</span>
              <input
                type="password"
                name="password"
                autoComplete="current-password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                placeholder="Пароль"
                required
              />
            </label>

            {error !== null && (
              <p className="alert alert--error" role="alert">
                {error}
              </p>
            )}

            <button className="button button--primary button--block" type="submit" disabled={submitting}>
              {submitting ? 'Входим…' : 'Войти'}
            </button>
          </form>

          <p className="form-hint">
            Регистрация учётной записи появится в следующей части. Пока вход
            доступен только созданным заранее пользователям.
          </p>
        </div>
      </section>
    </div>
  );
}
