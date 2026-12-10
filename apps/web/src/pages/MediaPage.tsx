import { useCallback, useEffect, useState, type DragEvent, type FormEvent } from 'react';
import { Link, useParams } from 'react-router-dom';
import {
  linkMedia,
  listMedia,
  listSources,
  mediaContentUrl,
  uploadMedia,
} from '../api/research';
import type {
  MediaKind,
  MediaLinkRole,
  MediaObject,
  MediaTargetType,
  Source,
} from '../api/types';
import { humanErrorMessage } from '../lib/errors';
import {
  MEDIA_KIND_LABELS,
  MEDIA_ROLE_LABELS,
  MEDIA_TARGET_LABELS,
  formatBytes,
  mediaDisplayName,
  mediaIsImage,
  shortSha256,
  sourceDisplayName,
} from '../lib/research';

const MEDIA_KIND_ORDER: readonly MediaKind[] = [
  'document',
  'photo',
  'audio',
  'video',
  'other',
];

const LINK_TARGET_ORDER: readonly MediaTargetType[] = ['person', 'event', 'source'];

const LINK_ROLE_ORDER: readonly MediaLinkRole[] = [
  'portrait',
  'document',
  'illustration',
  'other',
];

interface UploadFormProps {
  treeId: string;
  sources: readonly Source[];
  onUploaded: (object: MediaObject) => void;
}

/** Форма загрузки: файл, подпись, тип и источник. */
function UploadForm({ treeId, sources, onUploaded }: UploadFormProps) {
  const [file, setFile] = useState<File | null>(null);
  const [caption, setCaption] = useState('');
  const [kind, setKind] = useState<MediaKind | ''>('');
  const [sourceId, setSourceId] = useState('');
  const [dragging, setDragging] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  function takeFile(next: File | null) {
    setFile(next);
    if (next !== null) {
      setError(null);
    }
  }

  function handleDrop(event: DragEvent<HTMLDivElement>) {
    event.preventDefault();
    setDragging(false);
    const dropped = event.dataTransfer.files.item(0);
    if (dropped !== null) {
      takeFile(dropped);
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (file === null) {
      setError('Выберите файл для загрузки.');
      return;
    }

    setUploading(true);
    setError(null);
    try {
      const created = await uploadMedia(treeId, {
        file,
        caption,
        ...(kind === '' ? {} : { kind }),
        ...(sourceId === '' ? {} : { sourceId }),
      });
      onUploaded(created);
      setFile(null);
      setCaption('');
      setKind('');
      setSourceId('');
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось загрузить файл.'));
    } finally {
      setUploading(false);
    }
  }

  return (
    <form className="card-form" onSubmit={(event) => void handleSubmit(event)}>
      <div
        className={`drop-zone${dragging ? ' drop-zone--active' : ''}`}
        onDragOver={(event) => {
          event.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={handleDrop}
      >
        <p className="drop-zone-title">
          {file === null ? 'Перетащите файл сюда' : `Выбран файл: ${file.name}`}
        </p>
        <p className="muted">
          Скан, фотография, аудио или видео до 50 МБ. Оригинал сохраняется без
          изменений.
        </p>
        <label className="button button--ghost button--small">
          Выбрать файл
          <input
            className="visually-hidden"
            type="file"
            aria-label="Файл"
            accept="image/*,application/pdf,audio/*,video/*"
            onChange={(event) => takeFile(event.target.files?.item(0) ?? null)}
          />
        </label>
      </div>

      <div className="form-grid">
        <label className="field">
          <span className="field-label">Подпись</span>
          <input
            type="text"
            value={caption}
            onChange={(event) => setCaption(event.target.value)}
            placeholder="Что изображено или что это за документ"
          />
        </label>

        <label className="field">
          <span className="field-label">Тип</span>
          <select
            value={kind}
            onChange={(event) => setKind(event.target.value as MediaKind | '')}
          >
            <option value="">Определить автоматически</option>
            {MEDIA_KIND_ORDER.map((item) => (
              <option key={item} value={item}>
                {MEDIA_KIND_LABELS[item]}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Источник</span>
          <select value={sourceId} onChange={(event) => setSourceId(event.target.value)}>
            <option value="">Не привязывать к источнику</option>
            {sources.map((source) => (
              <option key={source.id} value={source.id}>
                {sourceDisplayName(source)}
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
        <button className="button button--primary" type="submit" disabled={uploading}>
          {uploading ? 'Загружаем…' : 'Загрузить файл'}
        </button>
      </div>
    </form>
  );
}

interface LinkFormProps {
  mediaId: string;
  sources: readonly Source[];
  onLinked: () => void;
  onCancel: () => void;
}

/** Привязка медиаобъекта к персоне, событию или источнику. */
function LinkForm({ mediaId, sources, onLinked, onCancel }: LinkFormProps) {
  const [targetType, setTargetType] = useState<MediaTargetType>('person');
  const [targetId, setTargetId] = useState('');
  const [role, setRole] = useState<MediaLinkRole>('other');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (targetId.trim() === '') {
      setError('Укажите объект привязки.');
      return;
    }

    setSaving(true);
    setError(null);
    try {
      await linkMedia(mediaId, {
        targetType,
        targetId: targetId.trim(),
        role,
      });
      onLinked();
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось привязать документ.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form
      className="evidence-form"
      aria-label="Привязка документа"
      onSubmit={(event) => void handleSubmit(event)}
    >
      <div className="form-grid">
        <label className="field">
          <span className="field-label">К чему привязать</span>
          <select
            value={targetType}
            onChange={(event) => {
              setTargetType(event.target.value as MediaTargetType);
              setTargetId('');
            }}
          >
            {LINK_TARGET_ORDER.map((item) => (
              <option key={item} value={item}>
                {MEDIA_TARGET_LABELS[item]}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Роль</span>
          <select value={role} onChange={(event) => setRole(event.target.value as MediaLinkRole)}>
            {LINK_ROLE_ORDER.map((item) => (
              <option key={item} value={item}>
                {MEDIA_ROLE_LABELS[item]}
              </option>
            ))}
          </select>
        </label>

        <label className="field form-grid__wide">
          <span className="field-label">
            {targetType === 'source' ? 'Источник' : 'Идентификатор (UUID)'}
          </span>
          {targetType === 'source' ? (
            <select value={targetId} onChange={(event) => setTargetId(event.target.value)}>
              <option value="">Выберите источник</option>
              {sources.map((source) => (
                <option key={source.id} value={source.id}>
                  {sourceDisplayName(source)}
                </option>
              ))}
            </select>
          ) : (
            <input
              type="text"
              value={targetId}
              onChange={(event) => setTargetId(event.target.value)}
              placeholder="Идентификатор из адреса карточки"
            />
          )}
        </label>
      </div>

      {error !== null && (
        <p className="alert alert--error" role="alert">
          {error}
        </p>
      )}

      <div className="form-actions">
        <button
          className="button button--primary button--small"
          type="submit"
          disabled={saving}
        >
          {saving ? 'Привязываем…' : 'Привязать'}
        </button>
        <button className="button button--ghost button--small" type="button" onClick={onCancel}>
          Отмена
        </button>
      </div>
    </form>
  );
}

/** Галерея документов дерева: загрузка, просмотр оригинала и привязки. */
export function MediaPage() {
  const { treeId } = useParams<{ treeId: string }>();
  const [media, setMedia] = useState<MediaObject[]>([]);
  const [sources, setSources] = useState<Source[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [linkOpenFor, setLinkOpenFor] = useState<string | null>(null);

  const load = useCallback(async () => {
    if (treeId === undefined) {
      setError('Не указан идентификатор дерева.');
      setLoading(false);
      return;
    }

    setLoading(true);
    setError(null);
    try {
      const [mediaResult, sourcesResult] = await Promise.allSettled([
        listMedia(treeId),
        listSources(treeId),
      ]);
      if (mediaResult.status === 'rejected') {
        setMedia([]);
        setError(humanErrorMessage(mediaResult.reason, 'Не удалось загрузить документы.'));
        return;
      }
      setMedia(mediaResult.value);
      setSources(sourcesResult.status === 'fulfilled' ? sourcesResult.value : []);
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
        <Link to={`/trees/${treeId ?? ''}`}>Дерево</Link>
        <span aria-hidden="true">/</span>
        <span>Документы</span>
      </nav>

      <header className="page-header page-header--split">
        <div>
          <p className="eyebrow">Исследование</p>
          <h1>Документы и фотографии</h1>
          <p className="page-lead">
            Сканы, снимки и записи дерева. Оригинал открывается без изменений,
            а привязка связывает документ с персоной, событием или источником.
          </p>
        </div>
        <div className="page-actions">
          <Link className="button button--ghost" to={`/trees/${treeId ?? ''}`}>
            ← К дереву
          </Link>
          <Link className="button button--ghost" to={`/trees/${treeId ?? ''}/sources`}>
            Источники
          </Link>
        </div>
      </header>

      {treeId !== undefined && (
        <UploadForm
          treeId={treeId}
          sources={sources}
          onUploaded={(object) => {
            setMedia((current) => {
              const exists = current.some((item) => item.id === object.id);
              if (exists) {
                return current.map((item) => (item.id === object.id ? object : item));
              }
              return [object, ...current];
            });
            setNotice(
              media.some((item) => item.id === object.id)
                ? 'Такой файл уже был загружен — показываем существующий объект.'
                : 'Файл загружен.',
            );
          }}
        />
      )}

      {notice !== null && (
        <p className="alert alert--info" role="status">
          {notice}
        </p>
      )}

      <section aria-labelledby="media-title">
        <div className="section-header">
          <h2 id="media-title">Галерея</h2>
          {!loading && error === null && <span className="count-badge">{media.length}</span>}
        </div>

        {loading && (
          <p className="state" role="status">
            Загружаем документы…
          </p>
        )}

        {!loading && error !== null && (
          <div className="alert alert--error" role="alert">
            <p>{error}</p>
            <button className="button button--ghost" type="button" onClick={() => void load()}>
              Повторить
            </button>
          </div>
        )}

        {!loading && error === null && media.length === 0 && (
          <div className="empty-state">
            <h3>Документов пока нет</h3>
            <p>
              Загрузите первый скан или фотографию — файл сохранится в дереве и
              появится в галерее.
            </p>
          </div>
        )}

        {!loading && error === null && media.length > 0 && (
          <ul className="media-grid">
            {media.map((object) => {
              const source =
                object.sourceId === null
                  ? undefined
                  : sources.find((candidate) => candidate.id === object.sourceId);
              const linkOpen = linkOpenFor === object.id;
              return (
                <li className="media-card" key={object.id}>
                  <a
                    className="media-preview"
                    href={mediaContentUrl(object.id)}
                    target="_blank"
                    rel="noreferrer"
                    aria-label={`Оригинал: ${mediaDisplayName(object)}`}
                  >
                    {mediaIsImage(object) ? (
                      <img
                        src={mediaContentUrl(object.id)}
                        alt={mediaDisplayName(object)}
                        loading="lazy"
                      />
                    ) : (
                      <span className="media-file-icon">
                        {MEDIA_KIND_LABELS[object.kind]}
                      </span>
                    )}
                  </a>
                  <div className="media-body">
                    <h3>{mediaDisplayName(object)}</h3>
                    <p className="muted">
                      <span className="badge badge--soft">
                        {MEDIA_KIND_LABELS[object.kind]}
                      </span>{' '}
                      {formatBytes(object.sizeBytes)}
                      {object.width > 0 && object.height > 0
                        ? ` · ${object.width}×${object.height}`
                        : ''}
                    </p>
                    <p className="muted media-hash" title={object.sha256}>
                      SHA-256: {shortSha256(object.sha256)}
                    </p>
                    {object.sourceId !== null && (
                      <p className="media-source">
                        Источник:{' '}
                        <Link to={`/sources/${encodeURIComponent(object.sourceId)}`}>
                          {source === undefined ? 'Открыть' : sourceDisplayName(source)}
                        </Link>
                      </p>
                    )}
                    <div className="media-actions">
                      <a
                        className="button button--ghost button--small"
                        href={mediaContentUrl(object.id)}
                        target="_blank"
                        rel="noreferrer"
                      >
                        Оригинал
                      </a>
                      <button
                        className="button button--ghost button--small"
                        type="button"
                        onClick={() => setLinkOpenFor(linkOpen ? null : object.id)}
                      >
                        Привязать
                      </button>
                    </div>

                    {linkOpen && (
                      <LinkForm
                        mediaId={object.id}
                        sources={sources}
                        onLinked={() => {
                          setLinkOpenFor(null);
                          setNotice('Документ привязан.');
                        }}
                        onCancel={() => setLinkOpenFor(null)}
                      />
                    )}
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </div>
  );
}
