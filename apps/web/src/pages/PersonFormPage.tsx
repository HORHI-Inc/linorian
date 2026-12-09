import { useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { createPerson } from '../api/client';
import type { LivingStatus, Sex } from '../api/types';
import { humanErrorMessage } from '../lib/errors';

const SEX_OPTIONS: Array<{ value: Sex; label: string }> = [
  { value: 'unknown', label: 'Неизвестно' },
  { value: 'male', label: 'Мужской' },
  { value: 'female', label: 'Женский' },
];

const LIVING_STATUS_OPTIONS: Array<{ value: LivingStatus; label: string }> = [
  { value: 'unknown', label: 'Неизвестно' },
  { value: 'living', label: 'Живой' },
  { value: 'deceased', label: 'Умерший' },
];

/**
 * Создание персоны в дереве: имя, фамилия, отчество, пол и статус жизни.
 * Первое имя всегда сохраняется с типом «при рождении»; после успеха
 * открывается карточка созданной персоны.
 */
export function PersonFormPage() {
  const { treeId } = useParams<{ treeId: string }>();
  const navigate = useNavigate();
  const [given, setGiven] = useState('');
  const [surname, setSurname] = useState('');
  const [patronymic, setPatronymic] = useState('');
  const [sex, setSex] = useState<Sex>('unknown');
  const [livingStatus, setLivingStatus] = useState<LivingStatus>('unknown');
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const treeLink = `/trees/${treeId ?? ''}`;

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (given.trim() === '' && surname.trim() === '') {
      setError('Введите имя или фамилию.');
      return;
    }
    if (treeId === undefined) {
      setError('Не указан идентификатор дерева.');
      return;
    }

    setSaving(true);
    setError(null);
    try {
      const person = await createPerson(treeId, {
        name: {
          given: given.trim(),
          surname: surname.trim(),
          patronymic: patronymic.trim(),
          kind: 'birth',
        },
        sex,
        livingStatus,
      });
      navigate(`/persons/${encodeURIComponent(person.id)}`, { replace: true });
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось создать персону.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="page">
      <nav className="breadcrumbs" aria-label="Навигационная цепочка">
        <Link to="/trees">Мои деревья</Link>
        <span aria-hidden="true">/</span>
        <Link to={treeLink}>Дерево</Link>
        <span aria-hidden="true">/</span>
        <span>Новая персона</span>
      </nav>

      <header className="page-header">
        <p className="eyebrow">Дерево</p>
        <h1>Новая персона</h1>
        <p className="page-lead">
          Заполните известные данные. Достаточно имени или фамилии — остальное
          можно уточнить позже в карточке.
        </p>
      </header>

      <form className="card-form" noValidate onSubmit={(event) => void handleSubmit(event)}>
        <div className="form-grid">
          <label className="field">
            <span className="field-label">Имя</span>
            <input
              type="text"
              name="given"
              autoComplete="off"
              value={given}
              onChange={(event) => setGiven(event.target.value)}
              placeholder="Например, Николай"
            />
          </label>

          <label className="field">
            <span className="field-label">Фамилия</span>
            <input
              type="text"
              name="surname"
              autoComplete="off"
              value={surname}
              onChange={(event) => setSurname(event.target.value)}
              placeholder="Например, Романов"
            />
          </label>

          <label className="field">
            <span className="field-label">Отчество</span>
            <input
              type="text"
              name="patronymic"
              autoComplete="off"
              value={patronymic}
              onChange={(event) => setPatronymic(event.target.value)}
              placeholder="Например, Александрович"
            />
          </label>

          <label className="field">
            <span className="field-label">Пол</span>
            <select value={sex} onChange={(event) => setSex(event.target.value as Sex)}>
              {SEX_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </select>
          </label>

          <label className="field">
            <span className="field-label">Статус жизни</span>
            <select
              value={livingStatus}
              onChange={(event) => setLivingStatus(event.target.value as LivingStatus)}
            >
              {LIVING_STATUS_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </select>
          </label>
        </div>

        {error !== null && (
          <p className="alert alert--error" role="alert">
            {error}
          </p>
        )}

        <div className="form-actions">
          <button className="button button--primary" type="submit" disabled={saving}>
            {saving ? 'Создаём…' : 'Создать персону'}
          </button>
          <Link className="button button--ghost" to={treeLink}>
            Отмена
          </Link>
        </div>
      </form>
    </div>
  );
}
