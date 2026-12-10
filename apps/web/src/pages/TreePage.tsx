import { useCallback, useEffect, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { getTree, listPersons } from '../api/client';
import type { Person, TreeWithRole } from '../api/types';
import { MapView } from '../components/MapView';
import { humanErrorMessage } from '../lib/errors';
import { ROLE_LABELS } from '../lib/labels';
import { personDisplayName, personInitials, personLifespan } from '../lib/person';
import { SearchPanel } from './SearchPanel';

/**
 * Страница дерева: список персон и точка входа в карточку.
 * Визуализация (canvas) — следующий этап, пока здесь только данные.
 */
export function TreePage() {
  const { treeId } = useParams<{ treeId: string }>();
  const [tree, setTree] = useState<TreeWithRole | null>(null);
  const [persons, setPersons] = useState<Person[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    if (treeId === undefined) {
      setError('Не указан идентификатор дерева.');
      setLoading(false);
      return;
    }

    setLoading(true);
    setError(null);
    try {
      const [loadedTree, loadedPersons] = await Promise.all([
        getTree(treeId),
        listPersons(treeId),
      ]);
      setTree(loadedTree);
      setPersons(loadedPersons);
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось загрузить дерево.'));
    } finally {
      setLoading(false);
    }
  }, [treeId]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <div className="page">
      <nav className="breadcrumbs" aria-label="Навигационная цепочка">
        <Link to="/trees">Мои деревья</Link>
        <span aria-hidden="true">/</span>
        <span>{tree?.name ?? 'Дерево'}</span>
      </nav>

      <header className="page-header page-header--split">
        <div>
          <p className="eyebrow">Дерево</p>
          <h1>{tree?.name ?? 'Дерево'}</h1>
          {tree !== null && (
            <p className="muted">
              Ваша роль: <span className="badge badge--soft">{ROLE_LABELS[tree.role]}</span>
            </p>
          )}
        </div>
        <div className="page-actions">
          <Link
            className="button button--ghost"
            to={
              persons.length > 0
                ? `/trees/${treeId ?? ''}/tree?centerPersonId=${encodeURIComponent(persons[0].id)}`
                : `/trees/${treeId ?? ''}/tree`
            }
          >
            Показать дерево
          </Link>
          <Link
            className="button button--primary"
            to={`/trees/${treeId ?? ''}/persons/new`}
          >
            Добавить персону
          </Link>
        </div>
      </header>

      {treeId !== undefined && (
        <nav className="research-nav" aria-label="Разделы исследования">
          <Link className="research-nav-card" to={`/trees/${treeId}/sources`}>
            <span className="research-nav-title">Источники</span>
            <span className="research-nav-note">
              Архивы, книги и записи, за которыми стоят доказательства
            </span>
          </Link>
          <Link className="research-nav-card" to={`/trees/${treeId}/media`}>
            <span className="research-nav-title">Документы</span>
            <span className="research-nav-note">
              Сканы, фотографии и записи с привязкой к персонам
            </span>
          </Link>
          <Link className="research-nav-card" to={`/trees/${treeId}/places`}>
            <span className="research-nav-title">Места</span>
            <span className="research-nav-note">
              Исторические названия, координаты и карта дерева
            </span>
          </Link>
        </nav>
      )}

      {treeId !== undefined && <SearchPanel treeId={treeId} />}

      {loading && (
        <p className="state" role="status">
          Загружаем дерево…
        </p>
      )}

      {!loading && error !== null && (
        <div className="alert alert--error" role="alert">
          <p>{error}</p>
          <div className="alert-actions">
            <button className="button button--ghost" type="button" onClick={() => void load()}>
              Повторить
            </button>
            <Link className="button button--ghost" to="/trees">
              ← К деревьям
            </Link>
          </div>
        </div>
      )}

      {!loading && error === null && (
        <section aria-labelledby="persons-title">
          <div className="section-header">
            <h2 id="persons-title">Персоны</h2>
            <span className="count-badge">{persons.length}</span>
          </div>

          {persons.length === 0 ? (
            <div className="empty-state">
              <h3>В дереве пока нет персон</h3>
              <p>
                Следующий шаг — добавить первую персону. До этого дереву нечего
                показать.
              </p>
            </div>
          ) : (
            <ul className="person-list">
              {persons.map((person) => (
                <li key={person.id}>
                  <Link className="person-row" to={`/persons/${person.id}`}>
                    <span className="avatar avatar--small" aria-hidden="true">
                      {personInitials(person)}
                    </span>
                    <span className="person-row-main">
                      <span className="person-row-name">{personDisplayName(person)}</span>
                      <span className="person-row-dates">{personLifespan(person) || 'Даты неизвестны'}</span>
                    </span>
                    <span className="person-row-arrow" aria-hidden="true">
                      →
                    </span>
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}

      {treeId !== undefined && <MapView treeId={treeId} />}

      <p className="muted footnote">
        Вид дерева на Canvas открывается кнопкой «Показать дерево». Список
        персон ниже остаётся доступной альтернативой для браузеров без WebGL.
      </p>
    </div>
  );
}
