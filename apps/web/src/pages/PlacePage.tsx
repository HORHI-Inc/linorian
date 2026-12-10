import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Link, useParams } from 'react-router-dom';
import { ApiError } from '../api/client';
import { addPlaceName, getPlace } from '../api/research';
import type { PlaceDetail, PlaceName } from '../api/types';
import { humanErrorMessage } from '../lib/errors';
import {
  COORD_SOURCE_LABELS,
  PLACE_KIND_LABELS,
  placeCoordinates,
  placeDisplayName,
  placeNameWithPeriod,
} from '../lib/research';

interface AddPlaceNameFormProps {
  placeId: string;
  onCreated: (name: PlaceName) => void;
  onCancel: () => void;
}

/** Форма исторического названия: имя, язык, транслитерация и период. */
function AddPlaceNameForm({ placeId, onCreated, onCancel }: AddPlaceNameFormProps) {
  const [name, setName] = useState('');
  const [language, setLanguage] = useState('ru');
  const [transliteration, setTransliteration] = useState('');
  const [periodStart, setPeriodStart] = useState('');
  const [periodEnd, setPeriodEnd] = useState('');
  const [preferred, setPreferred] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = name.trim();
    if (trimmed === '') {
      setError('Введите название места.');
      return;
    }

    const start = periodStart.trim() === '' ? undefined : Number(periodStart.trim());
    const end = periodEnd.trim() === '' ? undefined : Number(periodEnd.trim());
    if (
      (start !== undefined && !Number.isInteger(start)) ||
      (end !== undefined && !Number.isInteger(end))
    ) {
      setError('Годы периода должны быть целыми числами.');
      return;
    }
    if (start !== undefined && end !== undefined && start > end) {
      setError('Начало периода позже его конца.');
      return;
    }

    setSaving(true);
    setError(null);
    try {
      const created = await addPlaceName(placeId, {
        name: trimmed,
        language: language.trim(),
        transliteration: transliteration.trim(),
        ...(start === undefined ? {} : { periodStart: start }),
        ...(end === undefined ? {} : { periodEnd: end }),
        preferred,
      });
      onCreated(created);
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось добавить название.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form className="inline-form" onSubmit={(event) => void handleSubmit(event)}>
      <div className="form-grid">
        <label className="field form-grid__wide">
          <span className="field-label">Название</span>
          <input
            type="text"
            value={name}
            onChange={(event) => setName(event.target.value)}
            placeholder="Например: Санкт-Петербург"
          />
        </label>

        <label className="field">
          <span className="field-label">Язык</span>
          <input
            type="text"
            value={language}
            onChange={(event) => setLanguage(event.target.value)}
            placeholder="ru, de, fi"
          />
        </label>

        <label className="field">
          <span className="field-label">Транслитерация</span>
          <input
            type="text"
            value={transliteration}
            onChange={(event) => setTransliteration(event.target.value)}
            placeholder="Sankt-Peterburg"
          />
        </label>

        <label className="field">
          <span className="field-label">Начало периода</span>
          <input
            type="text"
            inputMode="numeric"
            value={periodStart}
            onChange={(event) => setPeriodStart(event.target.value)}
            placeholder="1703"
          />
        </label>

        <label className="field">
          <span className="field-label">Конец периода</span>
          <input
            type="text"
            inputMode="numeric"
            value={periodEnd}
            onChange={(event) => setPeriodEnd(event.target.value)}
            placeholder="1914"
          />
        </label>

        <label className="checkbox-field form-grid__wide">
          <input
            type="checkbox"
            checked={preferred}
            onChange={(event) => setPreferred(event.target.checked)}
          />
          <span>Сделать основным названием</span>
        </label>
      </div>

      {error !== null && (
        <p className="alert alert--error" role="alert">
          {error}
        </p>
      )}

      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={saving}>
          {saving ? 'Сохраняем…' : 'Сохранить название'}
        </button>
        <button className="button button--ghost" type="button" onClick={onCancel}>
          Отмена
        </button>
      </div>
    </form>
  );
}

/** Карточка места: координаты и исторические названия. */
export function PlacePage() {
  const { placeId } = useParams<{ placeId: string }>();
  const [place, setPlace] = useState<PlaceDetail | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notFound, setNotFound] = useState(false);
  const [nameFormOpen, setNameFormOpen] = useState(false);

  const load = useCallback(async () => {
    if (placeId === undefined) {
      setError('Не указан идентификатор места.');
      setLoading(false);
      return;
    }

    setLoading(true);
    setError(null);
    setNotFound(false);
    try {
      setPlace(await getPlace(placeId));
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 404) {
        setNotFound(true);
      } else {
        setError(humanErrorMessage(cause, 'Не удалось загрузить место.'));
      }
    } finally {
      setLoading(false);
    }
  }, [placeId]);

  useEffect(() => {
    void load();
  }, [load]);

  if (loading) {
    return (
      <div className="page">
        <p className="state" role="status">
          Загружаем место…
        </p>
      </div>
    );
  }

  if (notFound) {
    return (
      <div className="page">
        <div className="empty-state">
          <h1>Место не найдено</h1>
          <p>Возможно, запись удалена или у вас нет доступа к этому дереву.</p>
          <Link className="button button--ghost" to="/trees">
            ← К деревьям
          </Link>
        </div>
      </div>
    );
  }

  if (error !== null || place === null) {
    return (
      <div className="page">
        <div className="alert alert--error" role="alert">
          <p>{error ?? 'Не удалось загрузить место.'}</p>
          <div className="alert-actions">
            <button className="button button--ghost" type="button" onClick={() => void load()}>
              Повторить
            </button>
            <Link className="button button--ghost" to="/trees">
              ← К деревьям
            </Link>
          </div>
        </div>
      </div>
    );
  }

  const title = placeDisplayName(place, place.names);
  const coordinates = placeCoordinates(place);
  const hasCoordinates = coordinates !== '';

  return (
    <div className="page">
      <nav className="breadcrumbs" aria-label="Навигационная цепочка">
        <Link to="/trees">Мои деревья</Link>
        <span aria-hidden="true">/</span>
        <Link to={`/trees/${place.treeId}`}>Дерево</Link>
        <span aria-hidden="true">/</span>
        <Link to={`/trees/${place.treeId}/places`}>Места</Link>
        <span aria-hidden="true">/</span>
        <span>{title}</span>
      </nav>

      <header className="page-header page-header--split">
        <div>
          <p className="eyebrow">Место</p>
          <h1>{title}</h1>
          <div className="person-badges">
            <span className="badge badge--soft">{PLACE_KIND_LABELS[place.kind]}</span>
            {hasCoordinates && <span className="badge badge--soft">{coordinates}</span>}
            {place.coordSource.trim() !== '' && (
              <span className="badge badge--soft">
                {COORD_SOURCE_LABELS[
                  place.coordSource as keyof typeof COORD_SOURCE_LABELS
                ] ?? place.coordSource}
              </span>
            )}
          </div>
        </div>
        <div className="page-actions">
          <Link className="button button--ghost" to={`/trees/${place.treeId}`}>
            ← К дереву
          </Link>
          <Link className="button button--ghost" to={`/trees/${place.treeId}/places`}>
            ← К местам
          </Link>
          {hasCoordinates && (
            <Link className="button button--ghost" to={`/trees/${place.treeId}#map`}>
              На карте
            </Link>
          )}
        </div>
      </header>

      {place.parentId !== null && (
        <p className="muted">
          Родительское место:{' '}
          <Link to={`/places/${encodeURIComponent(place.parentId)}`}>открыть карточку</Link>
        </p>
      )}

      {place.notes.trim() !== '' && (
        <section className="notes">
          <h2>Заметки</h2>
          <p>{place.notes}</p>
        </section>
      )}

      <section aria-labelledby="place-names-title">
        <div className="section-header">
          <h2 id="place-names-title">Исторические названия</h2>
          <span className="count-badge">{place.names.length}</span>
          <button
            className="button button--ghost button--small section-header__action"
            type="button"
            onClick={() => setNameFormOpen((value) => !value)}
          >
            Добавить название
          </button>
        </div>

        {nameFormOpen && (
          <AddPlaceNameForm
            placeId={place.id}
            onCreated={(created) => {
              setPlace((current) =>
                current === null
                  ? current
                  : { ...current, names: [...current.names, created] },
              );
              setNameFormOpen(false);
            }}
            onCancel={() => setNameFormOpen(false)}
          />
        )}

        {place.names.length === 0 ? (
          <div className="empty-state">
            <h3>Названий пока нет</h3>
            <p>
              Добавьте историческое название с периодом — например, «Санкт-Петербург»
              для 1703–1914 годов.
            </p>
          </div>
        ) : (
          <ul className="name-list">
            {place.names.map((name) => (
              <li className="name-row" key={name.id}>
                <span className="name-row-text">
                  {placeNameWithPeriod(name)}
                  {name.preferred && <span className="badge badge--soft">Основное</span>}
                  {name.language.trim() !== '' && (
                    <span className="badge badge--soft">{name.language}</span>
                  )}
                  {name.transliteration.trim() !== '' && (
                    <span className="muted">{name.transliteration}</span>
                  )}
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="side-card side-card--muted">
        <h2>Координаты</h2>
        {hasCoordinates ? (
          <p>
            {coordinates} · {place.latitude ?? ''}, {place.longitude ?? ''}
          </p>
        ) : (
          <p className="muted">
            Координаты не заданы. Их можно указать вручную при создании места.
          </p>
        )}
      </section>
    </div>
  );
}
