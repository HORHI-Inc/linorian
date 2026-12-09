import { useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { searchPersons } from '../api/client';
import type { SearchHit } from '../api/types';
import { humanErrorMessage } from '../lib/errors';

interface SearchPanelProps {
  treeId: string;
}

/** Краткое имя совпадения: display, иначе части имени, иначе заглушка. */
function hitLabel(hit: SearchHit): string {
  if (hit.display.trim() !== '') {
    return hit.display;
  }
  const parts = [hit.given, hit.surname].filter(
    (part): part is string => part !== undefined && part.trim() !== '',
  );
  return parts.length === 0 ? 'Имя неизвестно' : parts.join(' ');
}

/**
 * Поиск по именам внутри дерева: строка в шапке и список совпадений со
 * ссылками на карточки. Поиск выполняется по нажатию кнопки или Enter и не
 * выходит за пределы дерева.
 */
export function SearchPanel({ treeId }: SearchPanelProps) {
  const [query, setQuery] = useState('');
  const [hits, setHits] = useState<SearchHit[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  function reset() {
    setHits(null);
    setError(null);
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = query.trim();
    if (trimmed === '') {
      reset();
      return;
    }

    setLoading(true);
    setError(null);
    try {
      setHits(await searchPersons(treeId, trimmed));
    } catch (cause) {
      setHits(null);
      setError(humanErrorMessage(cause, 'Не удалось выполнить поиск по дереву.'));
    } finally {
      setLoading(false);
    }
  }

  return (
    <section className="search-panel" aria-label="Панель поиска по дереву">
      <form className="search-form" role="search" onSubmit={(event) => void handleSubmit(event)}>
        <label className="search-field">
          <span className="field-label">Поиск по дереву</span>
          <input
            type="search"
            value={query}
            onChange={(event) => {
              setQuery(event.target.value);
              if (event.target.value.trim() === '') {
                reset();
              }
            }}
            placeholder="Имя или фамилия"
            aria-label="Поиск по дереву"
          />
        </label>
        <button className="button button--primary" type="submit" disabled={loading}>
          {loading ? 'Ищем…' : 'Найти'}
        </button>
      </form>

      {error !== null && (
        <p className="alert alert--error" role="alert">
          {error}
        </p>
      )}

      {hits !== null && (
        <div className="search-results" aria-label="Результаты поиска">
          {hits.length === 0 ? (
            <p className="muted">Ничего не найдено.</p>
          ) : (
            <>
              <p className="muted search-results-count">
                Найдено: {hits.length}
              </p>
              <ul className="search-results-list">
                {hits.map((hit) => (
                  <li key={hit.personId}>
                    <Link
                      className="search-result"
                      to={`/persons/${encodeURIComponent(hit.personId)}`}
                      onClick={reset}
                    >
                      <span className="search-result-name">{hitLabel(hit)}</span>
                      <span className="search-result-arrow" aria-hidden="true">
                        →
                      </span>
                    </Link>
                  </li>
                ))}
              </ul>
            </>
          )}
        </div>
      )}
    </section>
  );
}
