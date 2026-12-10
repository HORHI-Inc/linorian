import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from 'react';
import { Link, useParams } from 'react-router-dom';
import { ApiError } from '../api/client';
import {
  createCitation,
  getSource,
  listCitations,
  listMedia,
  listRepositories,
  mediaContentUrl,
} from '../api/research';
import type { Citation, MediaObject, Repository, Source } from '../api/types';
import { humanErrorMessage } from '../lib/errors';
import {
  REPOSITORY_KIND_LABELS,
  SOURCE_KIND_LABELS,
  citationSummary,
  formatBytes,
  mediaDisplayName,
  mediaIsImage,
  repositoryDisplayName,
  repositoryTrail,
  sourceDisplayName,
  sourceYearLabel,
} from '../lib/research';

interface AddCitationFormProps {
  sourceId: string;
  onCreated: (citation: Citation) => void;
  onCancel: () => void;
}

/** Форма добавления цитаты: страница, лист, текст и интерпретация. */
function AddCitationForm({ sourceId, onCreated, onCancel }: AddCitationFormProps) {
  const [page, setPage] = useState('');
  const [sheet, setSheet] = useState('');
  const [quote, setQuote] = useState('');
  const [interpretation, setInterpretation] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (quote.trim() === '') {
      setError('Введите текст цитаты.');
      return;
    }

    setSaving(true);
    setError(null);
    try {
      const created = await createCitation(sourceId, {
        page: page.trim(),
        sheet: sheet.trim(),
        quote: quote.trim(),
        interpretation: interpretation.trim(),
      });
      onCreated(created);
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось добавить цитату.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form className="inline-form" onSubmit={(event) => void handleSubmit(event)}>
      <div className="form-grid">
        <label className="field">
          <span className="field-label">Страница</span>
          <input type="text" value={page} onChange={(event) => setPage(event.target.value)} placeholder="12" />
        </label>

        <label className="field">
          <span className="field-label">Лист</span>
          <input type="text" value={sheet} onChange={(event) => setSheet(event.target.value)} placeholder="3 об." />
        </label>

        <label className="field form-grid__wide">
          <span className="field-label">Цитата</span>
          <textarea
            rows={3}
            value={quote}
            onChange={(event) => setQuote(event.target.value)}
            placeholder="Текст фрагмента источника"
          />
        </label>

        <label className="field form-grid__wide">
          <span className="field-label">Интерпретация</span>
          <textarea
            rows={2}
            value={interpretation}
            onChange={(event) => setInterpretation(event.target.value)}
            placeholder="Что этот фрагмент означает для утверждения"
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
          {saving ? 'Сохраняем…' : 'Сохранить цитату'}
        </button>
        <button className="button button--ghost" type="button" onClick={onCancel}>
          Отмена
        </button>
      </div>
    </form>
  );
}

function MetaRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="meta-row">
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

/** Карточка источника: архивная иерархия, цитаты и привязанные документы. */
export function SourcePage() {
  const { sourceId } = useParams<{ sourceId: string }>();
  const [source, setSource] = useState<Source | null>(null);
  const [repositories, setRepositories] = useState<Repository[]>([]);
  const [citations, setCitations] = useState<Citation[]>([]);
  const [media, setMedia] = useState<MediaObject[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notFound, setNotFound] = useState(false);
  const [citationsError, setCitationsError] = useState<string | null>(null);
  const [mediaError, setMediaError] = useState<string | null>(null);
  const [citationFormOpen, setCitationFormOpen] = useState(false);

  const load = useCallback(async () => {
    if (sourceId === undefined) {
      setError('Не указан идентификатор источника.');
      setLoading(false);
      return;
    }

    setLoading(true);
    setError(null);
    setNotFound(false);
    setCitationsError(null);
    setMediaError(null);
    try {
      const loaded = await getSource(sourceId);
      setSource(loaded);

      const [repositoriesResult, citationsResult, mediaResult] = await Promise.allSettled([
        listRepositories(loaded.treeId),
        listCitations(loaded.id),
        listMedia(loaded.treeId),
      ]);

      setRepositories(
        repositoriesResult.status === 'fulfilled' ? repositoriesResult.value : [],
      );

      if (citationsResult.status === 'fulfilled') {
        setCitations(citationsResult.value);
      } else {
        setCitations([]);
        setCitationsError(
          humanErrorMessage(citationsResult.reason, 'Не удалось загрузить цитаты.'),
        );
      }

      if (mediaResult.status === 'fulfilled') {
        setMedia(
          mediaResult.value.filter((object) => object.sourceId === loaded.id),
        );
      } else {
        setMedia([]);
        setMediaError(
          humanErrorMessage(mediaResult.reason, 'Не удалось загрузить документы.'),
        );
      }
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 404) {
        setNotFound(true);
      } else {
        setError(humanErrorMessage(cause, 'Не удалось загрузить источник.'));
      }
    } finally {
      setLoading(false);
    }
  }, [sourceId]);

  useEffect(() => {
    void load();
  }, [load]);

  if (loading) {
    return (
      <div className="page">
        <p className="state" role="status">
          Загружаем источник…
        </p>
      </div>
    );
  }

  if (notFound) {
    return (
      <div className="page">
        <div className="empty-state">
          <h1>Источник не найден</h1>
          <p>Возможно, запись удалена или у вас нет доступа к этому дереву.</p>
          <Link className="button button--ghost" to="/trees">
            ← К деревьям
          </Link>
        </div>
      </div>
    );
  }

  if (error !== null || source === null) {
    return (
      <div className="page">
        <div className="alert alert--error" role="alert">
          <p>{error ?? 'Не удалось загрузить источник.'}</p>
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

  const trail = repositoryTrail(repositories, source.repositoryId);
  const treeId = source.treeId;

  return (
    <div className="page">
      <nav className="breadcrumbs" aria-label="Навигационная цепочка">
        <Link to="/trees">Мои деревья</Link>
        <span aria-hidden="true">/</span>
        <Link to={`/trees/${treeId}`}>Дерево</Link>
        <span aria-hidden="true">/</span>
        <Link to={`/trees/${treeId}/sources`}>Источники</Link>
        <span aria-hidden="true">/</span>
        <span>{sourceDisplayName(source)}</span>
      </nav>

      <header className="page-header page-header--split">
        <div>
          <p className="eyebrow">Источник</p>
          <h1>{sourceDisplayName(source)}</h1>
          <div className="person-badges">
            <span className="badge badge--soft">{SOURCE_KIND_LABELS[source.kind]}</span>
            {sourceYearLabel(source) !== '' && (
              <span className="badge badge--soft">{sourceYearLabel(source)}</span>
            )}
            {source.author.trim() !== '' && (
              <span className="badge badge--soft">{source.author}</span>
            )}
          </div>
        </div>
        <div className="page-actions">
          <Link className="button button--ghost" to={`/trees/${treeId}`}>
            ← К дереву
          </Link>
          <Link className="button button--ghost" to={`/trees/${treeId}/sources`}>
            ← К источникам
          </Link>
          <Link className="button button--ghost" to={`/trees/${treeId}/media`}>
            Документы дерева
          </Link>
        </div>
      </header>

      <section className="side-card" aria-labelledby="source-meta-title">
        <div className="section-header">
          <h2 id="source-meta-title">Описание</h2>
        </div>
        <dl className="meta-list">
          <MetaRow label="Вид">{SOURCE_KIND_LABELS[source.kind]}</MetaRow>
          {source.publication.trim() !== '' && (
            <MetaRow label="Публикация">{source.publication}</MetaRow>
          )}
          {source.archiveReference.trim() !== '' && (
            <MetaRow label="Шифр в архиве">{source.archiveReference}</MetaRow>
          )}
          {source.license.trim() !== '' && (
            <MetaRow label="Лицензия">{source.license}</MetaRow>
          )}
          {source.accessTerms.trim() !== '' && (
            <MetaRow label="Условия доступа">{source.accessTerms}</MetaRow>
          )}
          {source.url.trim() !== '' && (
            <MetaRow label="Ссылка">
              <a href={source.url} target="_blank" rel="noreferrer">
                {source.url}
              </a>
            </MetaRow>
          )}
          {source.notes.trim() !== '' && <MetaRow label="Заметки">{source.notes}</MetaRow>}
        </dl>
      </section>

      <section aria-labelledby="archive-title">
        <div className="section-header">
          <h2 id="archive-title">Иерархия архива</h2>
          <span className="count-badge">{trail.length}</span>
        </div>

        {trail.length === 0 ? (
          <p className="muted">Источник не привязан к единице хранения архива.</p>
        ) : (
          <ol className="archive-trail">
            {trail.map((repository) => (
              <li className="archive-step" key={repository.id}>
                <span className="badge badge--soft">
                  {REPOSITORY_KIND_LABELS[repository.kind]}
                </span>
                <span className="archive-step-name">{repository.name}</span>
                {repository.referenceCode.trim() !== '' && (
                  <span className="muted">{repository.referenceCode}</span>
                )}
              </li>
            ))}
          </ol>
        )}
        {trail.length > 0 && (
          <p className="muted footnote">
            Путь: {trail.map((repository) => repositoryDisplayName(repository)).join(' → ')}
          </p>
        )}
      </section>

      <section aria-labelledby="citations-title">
        <div className="section-header">
          <h2 id="citations-title">Цитаты</h2>
          <span className="count-badge">{citations.length}</span>
          <button
            className="button button--ghost button--small section-header__action"
            type="button"
            onClick={() => setCitationFormOpen((value) => !value)}
          >
            Добавить цитату
          </button>
        </div>

        {citationFormOpen && (
          <AddCitationForm
            sourceId={source.id}
            onCreated={(created) => {
              setCitations((current) => [created, ...current]);
              setCitationFormOpen(false);
            }}
            onCancel={() => setCitationFormOpen(false)}
          />
        )}

        {citationsError !== null && (
          <div className="alert alert--error" role="alert">
            <p>{citationsError}</p>
            <button className="button button--ghost" type="button" onClick={() => void load()}>
              Повторить
            </button>
          </div>
        )}

        {citationsError === null && citations.length === 0 && (
          <div className="empty-state">
            <h3>Цитат пока нет</h3>
            <p>
              Добавьте фрагмент источника — страницу, лист и текст, — чтобы
              привязать его к утверждению как доказательство.
            </p>
          </div>
        )}

        {citations.length > 0 && (
          <ul className="citation-list">
            {citations.map((citation) => (
              <li className="citation-card" key={citation.id}>
                <div className="citation-head">
                  <h3>{citationSummary(citation)}</h3>
                </div>
                {citation.interpretation.trim() !== '' && (
                  <p className="citation-interpretation">
                    <span className="field-label">Интерпретация</span>
                    {citation.interpretation}
                  </p>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section aria-labelledby="source-media-title">
        <div className="section-header">
          <h2 id="source-media-title">Привязанные документы</h2>
          <span className="count-badge">{media.length}</span>
          <Link
            className="button button--ghost button--small section-header__action"
            to={`/trees/${treeId}/media`}
          >
            Галерея дерева
          </Link>
        </div>

        {mediaError !== null && <p className="alert alert--warning">{mediaError}</p>}

        {mediaError === null && media.length === 0 && (
          <p className="muted">
            К источнику пока не привязаны сканы. Загрузите документ в галерее и
            укажите этот источник.
          </p>
        )}

        {media.length > 0 && (
          <ul className="media-grid">
            {media.map((object) => (
              <li className="media-card" key={object.id}>
                <a
                  className="media-preview"
                  href={mediaContentUrl(object.id)}
                  target="_blank"
                  rel="noreferrer"
                >
                  {mediaIsImage(object) ? (
                    <img src={mediaContentUrl(object.id)} alt={mediaDisplayName(object)} loading="lazy" />
                  ) : (
                    <span className="media-file-icon">Документ</span>
                  )}
                </a>
                <div className="media-body">
                  <h3>{mediaDisplayName(object)}</h3>
                  <p className="muted">
                    {formatBytes(object.sizeBytes)}
                    {object.width > 0 && object.height > 0
                      ? ` · ${object.width}×${object.height}`
                      : ''}
                  </p>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
