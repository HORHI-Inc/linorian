import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Link, useParams } from 'react-router-dom';
import { addPlaceName, createPlace, listPlaceNames, listPlaces } from '../api/research';
import type { Place, PlaceKind, PlaceName } from '../api/types';
import { MapView } from '../components/MapView';
import { humanErrorMessage } from '../lib/errors';
import {
  PLACE_KIND_LABELS,
  PLACE_KIND_ORDER,
  placeCoordinates,
  placeDisplayName,
  placeNamePeriod,
} from '../lib/research';

/** Глубина места в иерархии для отступа в списке. */
function placeDepth(places: readonly Place[], place: Place): number {
  const byId = new Map(places.map((item) => [item.id, item]));
  const seen = new Set<string>();
  let depth = 0;
  let current = place;
  while (current.parentId !== null && depth < 20 && !seen.has(current.id)) {
    seen.add(current.id);
    const parent = byId.get(current.parentId);
    if (parent === undefined) {
      break;
    }
    depth += 1;
    current = parent;
  }
  return depth;
}

interface CreatePlaceFormProps {
  places: readonly Place[];
  names: Record<string, PlaceName[]>;
  onCreate: (input: {
    kind: PlaceKind;
    parentId?: string;
    latitude?: number;
    longitude?: number;
    name?: string;
    notes?: string;
  }) => Promise<void>;
  onCancel: () => void;
}

/** Форма создания места: вид, родитель, координаты и первое название. */
function CreatePlaceForm({ places, names, onCreate, onCancel }: CreatePlaceFormProps) {
  const [kind, setKind] = useState<PlaceKind>('city');
  const [parentId, setParentId] = useState('');
  const [latitude, setLatitude] = useState('');
  const [longitude, setLongitude] = useState('');
  const [name, setName] = useState('');
  const [notes, setNotes] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const latText = latitude.trim();
    const lonText = longitude.trim();
    if ((latText === '') !== (lonText === '')) {
      setError('Широта и долгота задаются вместе.');
      return;
    }

    let lat: number | undefined;
    let lon: number | undefined;
    if (latText !== '' && lonText !== '') {
      lat = Number(latText.replace(',', '.'));
      lon = Number(lonText.replace(',', '.'));
      if (!Number.isFinite(lat) || lat < -90 || lat > 90) {
        setError('Широта должна быть числом от −90 до 90.');
        return;
      }
      if (!Number.isFinite(lon) || lon < -180 || lon > 180) {
        setError('Долгота должна быть числом от −180 до 180.');
        return;
      }
    }

    setSaving(true);
    setError(null);
    try {
      await onCreate({
        kind,
        ...(parentId === '' ? {} : { parentId }),
        ...(lat === undefined || lon === undefined ? {} : { latitude: lat, longitude: lon }),
        ...(name.trim() === '' ? {} : { name: name.trim() }),
        ...(notes.trim() === '' ? {} : { notes: notes.trim() }),
      });
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось создать место.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form className="card-form" onSubmit={(event) => void handleSubmit(event)}>
      <div className="form-grid">
        <label className="field">
          <span className="field-label">Вид места</span>
          <select value={kind} onChange={(event) => setKind(event.target.value as PlaceKind)}>
            {PLACE_KIND_ORDER.map((item) => (
              <option key={item} value={item}>
                {PLACE_KIND_LABELS[item]}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Родительское место</span>
          <select value={parentId} onChange={(event) => setParentId(event.target.value)}>
            <option value="">Не задано</option>
            {places.map((place) => (
              <option key={place.id} value={place.id}>
                {placeDisplayName(place, names[place.id] ?? [])}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Широта</span>
          <input
            type="text"
            inputMode="decimal"
            value={latitude}
            onChange={(event) => setLatitude(event.target.value)}
            placeholder="55.7558"
          />
        </label>

        <label className="field">
          <span className="field-label">Долгота</span>
          <input
            type="text"
            inputMode="decimal"
            value={longitude}
            onChange={(event) => setLongitude(event.target.value)}
            placeholder="37.6173"
          />
        </label>

        <label className="field">
          <span className="field-label">Название</span>
          <input
            type="text"
            value={name}
            onChange={(event) => setName(event.target.value)}
            placeholder="Например: Санкт-Петербург"
          />
        </label>

        <label className="field form-grid__wide">
          <span className="field-label">Заметки</span>
          <textarea
            rows={2}
            value={notes}
            onChange={(event) => setNotes(event.target.value)}
            placeholder="Необязательно: что известно о месте"
          />
        </label>
      </div>

      {error !== null && (
        <p className="alert alert--error" role="alert">
          {error}
        </p>
      )}

      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={saving}>
          {saving ? 'Сохраняем…' : 'Создать место'}
        </button>
        <button className="button button--ghost" type="button" onClick={onCancel}>
          Отмена
        </button>
      </div>
    </form>
  );
}

/** Список мест дерева с поиском, иерархией и созданием. */
export function PlacesPage() {
  const { treeId } = useParams<{ treeId: string }>();
  const [places, setPlaces] = useState<Place[]>([]);
  const [names, setNames] = useState<Record<string, PlaceName[]>>({});
  const [query, setQuery] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [formOpen, setFormOpen] = useState(false);

  const load = useCallback(
    async (search: string) => {
      if (treeId === undefined) {
        setError('Не указан идентификатор дерева.');
        setLoading(false);
        return;
      }

      setLoading(true);
      setError(null);
      try {
        const loaded = await listPlaces(treeId, search);
        setPlaces(loaded);
        const nameResults = await Promise.allSettled(
          loaded.map((place) => listPlaceNames(place.id)),
        );
        const nextNames: Record<string, PlaceName[]> = {};
        loaded.forEach((place, index) => {
          const result = nameResults[index];
          nextNames[place.id] = result.status === 'fulfilled' ? result.value : [];
        });
        setNames(nextNames);
      } catch (cause) {
        setPlaces([]);
        setNames({});
        setError(humanErrorMessage(cause, 'Не удалось загрузить места.'));
      } finally {
        setLoading(false);
      }
    },
    [treeId],
  );

  useEffect(() => {
    void load('');
  }, [load]);

  async function handleSearch(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    await load(query);
  }

  async function handleCreate(input: {
    kind: PlaceKind;
    parentId?: string;
    latitude?: number;
    longitude?: number;
    name?: string;
    notes?: string;
  }) {
    if (treeId === undefined) {
      throw new Error('Не указан идентификатор дерева.');
    }
    const created = await createPlace(treeId, {
      kind: input.kind,
      ...(input.parentId === undefined ? {} : { parentId: input.parentId }),
      ...(input.latitude === undefined ? {} : { latitude: input.latitude }),
      ...(input.longitude === undefined ? {} : { longitude: input.longitude }),
      ...(input.notes === undefined ? {} : { notes: input.notes }),
    });

    let createdNames: PlaceName[] = [];
    if (input.name !== undefined && input.name !== '') {
      const name = await addPlaceName(created.id, { name: input.name, preferred: true });
      createdNames = [name];
    }
    setPlaces((current) => [created, ...current]);
    setNames((current) => ({ ...current, [created.id]: createdNames }));
    setFormOpen(false);
  }

  return (
    <div className="page">
      <nav className="breadcrumbs" aria-label="Навигационная цепочка">
        <Link to="/trees">Мои деревья</Link>
        <span aria-hidden="true">/</span>
        <Link to={`/trees/${treeId ?? ''}`}>Дерево</Link>
        <span aria-hidden="true">/</span>
        <span>Места</span>
      </nav>

      <header className="page-header page-header--split">
        <div>
          <p className="eyebrow">Исследование</p>
          <h1>Места</h1>
          <p className="page-lead">
            Исторические места дерева: страны, города, сёла, церкви и кладбища.
            У места может быть несколько названий для разных периодов.
          </p>
        </div>
        <div className="page-actions">
          <Link className="button button--ghost" to={`/trees/${treeId ?? ''}`}>
            ← К дереву
          </Link>
          <button
            className="button button--primary"
            type="button"
            onClick={() => setFormOpen((value) => !value)}
          >
            Добавить место
          </button>
        </div>
      </header>

      {treeId !== undefined && <MapView treeId={treeId} />}

      {formOpen && (
        <CreatePlaceForm
          places={places}
          names={names}
          onCreate={handleCreate}
          onCancel={() => setFormOpen(false)}
        />
      )}

      <form className="search-form" role="search" onSubmit={(event) => void handleSearch(event)}>
        <label className="search-field">
          <span className="field-label">Поиск по названию</span>
          <input
            type="search"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="Город, село, церковь"
          />
        </label>
        <button className="button button--ghost" type="submit">
          Найти
        </button>
      </form>

      <section aria-labelledby="places-title">
        <div className="section-header">
          <h2 id="places-title">Список мест</h2>
          {!loading && error === null && <span className="count-badge">{places.length}</span>}
        </div>

        {loading && (
          <p className="state" role="status">
            Загружаем места…
          </p>
        )}

        {!loading && error !== null && (
          <div className="alert alert--error" role="alert">
            <p>{error}</p>
            <button className="button button--ghost" type="button" onClick={() => void load(query)}>
              Повторить
            </button>
          </div>
        )}

        {!loading && error === null && places.length === 0 && (
          <div className="empty-state">
            <h3>{query.trim() === '' ? 'Мест пока нет' : 'Ничего не найдено'}</h3>
            <p>
              {query.trim() === ''
                ? 'Добавьте первое место с координатами — и оно появится на карте дерева.'
                : 'Попробуйте изменить запрос или очистите поле поиска.'}
            </p>
          </div>
        )}

        {!loading && error === null && places.length > 0 && (
          <ul className="research-list">
            {places.map((place) => {
              const placeNames = names[place.id] ?? [];
              const depth = placeDepth(places, place);
              return (
                <li key={place.id}>
                  <Link
                    className="research-row"
                    to={`/places/${encodeURIComponent(place.id)}`}
                    style={{ paddingInlineStart: `${(0.75 + depth * 1.1).toFixed(2)}rem` }}
                  >
                    <span className="research-row-main">
                      <span className="research-row-title">
                        {placeDisplayName(place, placeNames)}
                      </span>
                      <span className="research-row-meta">
                        <span className="badge badge--soft">
                          {PLACE_KIND_LABELS[place.kind]}
                        </span>
                        {placeCoordinates(place) !== '' && (
                          <span>{placeCoordinates(place)}</span>
                        )}
                        {placeNames.length > 1 && (
                          <span>Названий: {placeNames.length}</span>
                        )}
                        {placeNames[0] !== undefined && placeNamePeriod(placeNames[0]) !== '' && (
                          <span>{placeNamePeriod(placeNames[0])}</span>
                        )}
                      </span>
                    </span>
                    <span className="person-row-arrow" aria-hidden="true">
                      →
                    </span>
                  </Link>
                </li>
              );
            })}
          </ul>
        )}
      </section>

      <p className="muted footnote">
        Координаты вводятся вручную или переносятся из проверенного источника.
        Массового геокодинга нет: место должно быть подтверждено человеком.
      </p>
    </div>
  );
}
