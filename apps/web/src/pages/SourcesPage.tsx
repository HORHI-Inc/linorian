import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Link, useParams } from 'react-router-dom';
import { createSource, listRepositories, listSources } from '../api/research';
import type { Repository, Source, SourceKind } from '../api/types';
import { humanErrorMessage } from '../lib/errors';
import {
  REPOSITORY_KIND_LABELS,
  SOURCE_KIND_LABELS,
  repositoryDisplayName,
  sourceDisplayName,
  sourceYearLabel,
} from '../lib/research';

const SOURCE_KIND_ORDER: readonly SourceKind[] = [
  'document',
  'book',
  'article',
  'website',
  'interview',
  'record',
  'photograph',
  'other',
];

interface CreateSourceFormProps {
  treeId: string;
  repositories: readonly Repository[];
  onCreated: (source: Source) => void;
  onCancel: () => void;
}

/** Форма создания источника: название, вид, архив, год, ссылка и шифр. */
function CreateSourceForm({
  treeId,
  repositories,
  onCreated,
  onCancel,
}: CreateSourceFormProps) {
  const [title, setTitle] = useState('');
  const [kind, setKind] = useState<SourceKind>('document');
  const [repositoryId, setRepositoryId] = useState('');
  const [year, setYear] = useState('');
  const [url, setUrl] = useState('');
  const [archiveReference, setArchiveReference] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmedTitle = title.trim();
    if (trimmedTitle === '') {
      setError('Введите название источника.');
      return;
    }

    const parsedYear = year.trim() === '' ? undefined : Number(year.trim());
    if (parsedYear !== undefined && !Number.isInteger(parsedYear)) {
      setError('Год должен быть целым числом.');
      return;
    }

    setSaving(true);
    setError(null);
    try {
      const created = await createSource(treeId, {
        title: trimmedTitle,
        kind,
        ...(repositoryId === '' ? {} : { repositoryId }),
        ...(parsedYear === undefined ? {} : { year: parsedYear }),
        ...(url.trim() === '' ? {} : { url: url.trim() }),
        ...(archiveReference.trim() === ''
          ? {}
          : { archiveReference: archiveReference.trim() }),
      });
      onCreated(created);
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось создать источник.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form className="card-form" onSubmit={(event) => void handleSubmit(event)}>
      <div className="form-grid">
        <label className="field form-grid__wide">
          <span className="field-label">Название источника</span>
          <input
            type="text"
            value={title}
            onChange={(event) => setTitle(event.target.value)}
            placeholder="Например: Метрическая книга Николаевского собора"
          />
        </label>

        <label className="field">
          <span className="field-label">Вид источника</span>
          <select value={kind} onChange={(event) => setKind(event.target.value as SourceKind)}>
            {SOURCE_KIND_ORDER.map((item) => (
              <option key={item} value={item}>
                {SOURCE_KIND_LABELS[item]}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Единица хранения</span>
          <select
            value={repositoryId}
            onChange={(event) => setRepositoryId(event.target.value)}
          >
            <option value="">Без единицы хранения</option>
            {repositories.map((repository) => (
              <option key={repository.id} value={repository.id}>
                {REPOSITORY_KIND_LABELS[repository.kind]}: {repositoryDisplayName(repository)}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Год</span>
          <input
            type="text"
            inputMode="numeric"
            value={year}
            onChange={(event) => setYear(event.target.value)}
            placeholder="1868"
          />
        </label>

        <label className="field">
          <span className="field-label">Ссылка (URL)</span>
          <input
            type="text"
            value={url}
            onChange={(event) => setUrl(event.target.value)}
            placeholder="https://…"
          />
        </label>

        <label className="field">
          <span className="field-label">Шифр в архиве</span>
          <input
            type="text"
            value={archiveReference}
            onChange={(event) => setArchiveReference(event.target.value)}
            placeholder="Ф. 19, оп. 1, д. 42"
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
          {saving ? 'Сохраняем…' : 'Создать источник'}
        </button>
        <button className="button button--ghost" type="button" onClick={onCancel}>
          Отмена
        </button>
      </div>
    </form>
  );
}

/** Страница источников дерева: поиск, список и создание. */
export function SourcesPage() {
  const { treeId } = useParams<{ treeId: string }>();
  const [sources, setSources] = useState<Source[]>([]);
  const [repositories, setRepositories] = useState<Repository[]>([]);
  const [query, setQuery] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [formOpen, setFormOpen] = useState(false);

  const load = useCallback(async (search: string) => {
    if (treeId === undefined) {
      setError('Не указан идентификатор дерева.');
      setLoading(false);
      return;
    }

    setLoading(true);
    setError(null);
    try {
      setSources(await listSources(treeId, search));
    } catch (cause) {
      setSources([]);
      setError(humanErrorMessage(cause, 'Не удалось загрузить источники.'));
    } finally {
      setLoading(false);
    }
  }, [treeId]);

  useEffect(() => {
    void load('');
  }, [load]);

  useEffect(() => {
    if (treeId === undefined) {
      return;
    }
    let cancelled = false;
    listRepositories(treeId)
      .then((items) => {
        if (!cancelled) {
          setRepositories(items);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setRepositories([]);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [treeId]);

  async function handleSearch(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    await load(query);
  }

  return (
    <div className="page">
      <nav className="breadcrumbs" aria-label="Навигационная цепочка">
        <Link to="/trees">Мои деревья</Link>
        <span aria-hidden="true">/</span>
        <Link to={`/trees/${treeId ?? ''}`}>Дерево</Link>
        <span aria-hidden="true">/</span>
        <span>Источники</span>
      </nav>

      <header className="page-header page-header--split">
        <div>
          <p className="eyebrow">Исследование</p>
          <h1>Источники</h1>
          <p className="page-lead">
            Архивные дела, книги и записи, на которые опираются утверждения.
            Цитаты из источника связывают доказательство с конкретным текстом.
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
            Добавить источник
          </button>
        </div>
      </header>

      {formOpen && (
        <CreateSourceForm
          treeId={treeId ?? ''}
          repositories={repositories}
          onCreated={(created) => {
            setSources((current) => [created, ...current]);
            setFormOpen(false);
          }}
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
            placeholder="Название источника или его часть"
          />
        </label>
        <button className="button button--ghost" type="submit">
          Найти
        </button>
      </form>

      <section aria-labelledby="sources-title">
        <div className="section-header">
          <h2 id="sources-title">Список источников</h2>
          {!loading && error === null && <span className="count-badge">{sources.length}</span>}
        </div>

        {loading && (
          <p className="state" role="status">
            Загружаем источники…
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

        {!loading && error === null && sources.length === 0 && (
          <div className="empty-state">
            <h3>{query.trim() === '' ? 'Источников пока нет' : 'Ничего не найдено'}</h3>
            <p>
              {query.trim() === ''
                ? 'Добавьте первый источник — архивное дело, книгу или запись, — чтобы привязать к нему цитаты.'
                : 'Попробуйте изменить запрос или очистите поле поиска.'}
            </p>
          </div>
        )}

        {!loading && error === null && sources.length > 0 && (
          <ul className="research-list">
            {sources.map((source) => (
              <li key={source.id}>
                <Link className="research-row" to={`/sources/${encodeURIComponent(source.id)}`}>
                  <span className="research-row-main">
                    <span className="research-row-title">{sourceDisplayName(source)}</span>
                    <span className="research-row-meta">
                      <span className="badge badge--soft">{SOURCE_KIND_LABELS[source.kind]}</span>
                      {sourceYearLabel(source) !== '' && <span>{sourceYearLabel(source)}</span>}
                      {source.author.trim() !== '' && <span>{source.author}</span>}
                      {source.archiveReference.trim() !== '' && (
                        <span>{source.archiveReference}</span>
                      )}
                    </span>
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
    </div>
  );
}
