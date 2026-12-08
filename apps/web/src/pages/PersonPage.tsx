import { useCallback, useEffect, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { ApiError, getPerson } from '../api/client';
import type { Person } from '../api/types';
import { humanErrorMessage } from '../lib/errors';
import {
  dateExpressionLabel,
  eventKindLabel,
  eventYear,
  livingStatusLabel,
  personDisplayName,
  personInitials,
  personLifeDates,
  sortEvents,
} from '../lib/person';

const TABS = [
  { id: 'info', label: 'Информация' },
  { id: 'sources', label: 'Источники' },
  { id: 'photos', label: 'Фотографии' },
] as const;

type TabId = (typeof TABS)[number]['id'];

/** Карточка персоны: шапка, вкладки и хронология событий. */
export function PersonPage() {
  const { personId } = useParams<{ personId: string }>();
  const [person, setPerson] = useState<Person | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notFound, setNotFound] = useState(false);
  const [tab, setTab] = useState<TabId>('info');

  const load = useCallback(async () => {
    if (personId === undefined) {
      setError('Не указан идентификатор персоны.');
      setLoading(false);
      return;
    }

    setLoading(true);
    setError(null);
    setNotFound(false);
    try {
      setPerson(await getPerson(personId));
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 404) {
        setNotFound(true);
      } else {
        setError(humanErrorMessage(cause, 'Не удалось загрузить карточку персоны.'));
      }
    } finally {
      setLoading(false);
    }
  }, [personId]);

  useEffect(() => {
    void load();
  }, [load]);

  if (loading) {
    return (
      <div className="page">
        <p className="state" role="status">
          Загружаем карточку…
        </p>
      </div>
    );
  }

  if (notFound) {
    return (
      <div className="page">
        <div className="empty-state">
          <h1>Персона не найдена</h1>
          <p>Возможно, запись удалена или у вас нет доступа к этому дереву.</p>
          <Link className="button button--ghost" to="/trees">
            ← К деревьям
          </Link>
        </div>
      </div>
    );
  }

  if (error !== null || person === null) {
    return (
      <div className="page">
        <div className="alert alert--error" role="alert">
          <p>{error ?? 'Не удалось загрузить карточку персоны.'}</p>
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

  const events = sortEvents(person.events);
  const lifeDates = personLifeDates(person);
  const treeLink =
    person.treeId === undefined ? null : `/trees/${person.treeId}`;

  return (
    <div className="page">
      <nav className="breadcrumbs" aria-label="Навигационная цепочка">
        <Link to="/trees">Мои деревья</Link>
        {treeLink !== null && (
          <>
            <span aria-hidden="true">/</span>
            <Link to={treeLink}>Дерево</Link>
          </>
        )}
        <span aria-hidden="true">/</span>
        <span>{personDisplayName(person)}</span>
      </nav>

      <header className="person-header">
        <span className="avatar avatar--large" aria-hidden="true">
          {personInitials(person)}
        </span>
        <div className="person-header-main">
          <h1>{personDisplayName(person)}</h1>
          <p className="person-dates">
            {lifeDates === '' ? 'Даты жизни неизвестны' : lifeDates}
          </p>
          <div className="person-badges">
            <span className={`badge badge--status badge--${person.livingStatus}`}>
              {livingStatusLabel(person)}
            </span>
            {person.names.length > 1 && (
              <span className="badge badge--soft">
                Вариантов имени: {person.names.length}
              </span>
            )}
          </div>
        </div>
        <div className="page-actions">
          {treeLink !== null ? (
            <Link className="button button--ghost" to={treeLink}>
              ← В дерево
            </Link>
          ) : (
            <Link className="button button--ghost" to="/trees">
              ← К деревьям
            </Link>
          )}
        </div>
      </header>

      <div className="tabs" role="tablist" aria-label="Разделы карточки персоны">
        {TABS.map((item) => (
          <button
            key={item.id}
            id={`tab-${item.id}`}
            className={`tab${tab === item.id ? ' tab--active' : ''}`}
            type="button"
            role="tab"
            aria-selected={tab === item.id}
            aria-controls={`panel-${item.id}`}
            onClick={() => setTab(item.id)}
          >
            {item.label}
          </button>
        ))}
      </div>

      {tab === 'info' && (
        <section
          id="panel-info"
          className="tab-panel"
          role="tabpanel"
          aria-labelledby="tab-info"
        >
          <div className="section-header">
            <h2>Хронология</h2>
            <span className="count-badge">{events.length}</span>
          </div>

          {events.length === 0 ? (
            <div className="empty-state">
              <h3>Событий пока нет</h3>
              <p>
                Хронология появится, когда API вернёт события персоны. Это
                следующий шаг после каркаса.
              </p>
            </div>
          ) : (
            <ol className="timeline">
              {events.map((event, index) => {
                const year = eventYear(event);
                const dateLabel = dateExpressionLabel(event.date);
                return (
                  <li className="timeline-item" key={event.id ?? `${event.kind}-${index}`}>
                    <span className="timeline-year">{year || '—'}</span>
                    <div className="timeline-body">
                      <div className="timeline-head">
                        <h3>{eventKindLabel(event)}</h3>
                        {dateLabel !== '' && dateLabel !== year && (
                          <span className="muted">{dateLabel}</span>
                        )}
                      </div>
                      {event.placeText !== undefined && event.placeText !== null && (
                        <p className="timeline-place">{event.placeText}</p>
                      )}
                      {event.description !== undefined && event.description !== null && (
                        <p>{event.description}</p>
                      )}
                    </div>
                  </li>
                );
              })}
            </ol>
          )}

          {person.notes !== undefined && person.notes !== null && (
            <section className="notes">
              <h2>Заметки</h2>
              <p>{person.notes}</p>
            </section>
          )}
        </section>
      )}

      {tab === 'sources' && (
        <section
          id="panel-sources"
          className="tab-panel"
          role="tabpanel"
          aria-labelledby="tab-sources"
        >
          <div className="empty-state">
            <h2>Источники</h2>
            <p>
              Здесь появятся архивные ссылки, цитаты и доказательства с ролью
              «подтверждает / опровергает». Раздел относится к этапу Research.
            </p>
          </div>
        </section>
      )}

      {tab === 'photos' && (
        <section
          id="panel-photos"
          className="tab-panel"
          role="tabpanel"
          aria-labelledby="tab-photos"
        >
          <div className="empty-state">
            <h2>Фотографии</h2>
            <p>
              Галерея фото и документов появится вместе с медиамодулем. Оригиналы
              и производные версии будут храниться раздельно.
            </p>
          </div>
        </section>
      )}
    </div>
  );
}
