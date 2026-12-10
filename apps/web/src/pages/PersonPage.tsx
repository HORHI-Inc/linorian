import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { Link, useParams } from 'react-router-dom';
import {
  addPersonName,
  ApiError,
  createEvent,
  getPerson,
  getPersonEvents,
  getTree,
  type EventDateInput,
  type PersonNameInput,
} from '../api/client';
import type { Person, PersonEvent, Role } from '../api/types';
import { AssertionsPanel } from '../components/AssertionsPanel';
import { humanErrorMessage } from '../lib/errors';
import {
  dateExpressionLabel,
  eventKindLabel,
  eventYear,
  livingStatusLabel,
  nameKindLabel,
  personDisplayName,
  personInitials,
  personLifeDates,
  sexLabel,
  sortEvents,
} from '../lib/person';
import { fetchTreeGraph, formatNodeYears } from '../tree/graph';
import type { TreeGraph, TreeGraphNode } from '../tree/graph';
import { SearchPanel } from './SearchPanel';

const TABS = [
  { id: 'info', label: 'Информация' },
  { id: 'sources', label: 'Источники' },
  { id: 'photos', label: 'Фотографии' },
] as const;

type TabId = (typeof TABS)[number]['id'];

const EVENT_KIND_OPTIONS = [
  { value: 'birth', label: 'Рождение' },
  { value: 'death', label: 'Смерть' },
  { value: 'marriage', label: 'Брак' },
  { value: 'divorce', label: 'Развод' },
  { value: 'residence', label: 'Место жительства' },
  { value: 'education', label: 'Образование' },
  { value: 'occupation', label: 'Работа' },
  { value: 'military', label: 'Военная служба' },
  { value: 'migration', label: 'Переезд' },
  { value: 'award', label: 'Награда' },
] as const;

const PRECISION_OPTIONS = [
  { value: 'unknown', label: 'Неизвестна' },
  { value: 'day', label: 'День' },
  { value: 'month', label: 'Месяц' },
  { value: 'year', label: 'Год' },
] as const;

const NAME_KIND_OPTIONS = [
  { value: 'birth', label: 'При рождении' },
  { value: 'married', label: 'В браке' },
  { value: 'alias', label: 'Псевдоним' },
  { value: 'patronymic', label: 'По отчеству' },
  { value: 'religious', label: 'Религиозное' },
  { value: 'other', label: 'Другое' },
] as const;

interface RelativeGroup {
  title: string;
  nodes: TreeGraphNode[];
}

/** Сгруппировать близких родственников по рёбрам среза графа. */
function buildRelativeGroups(graph: TreeGraph, personId: string): RelativeGroup[] {
  const byId = new Map(graph.nodes.map((node) => [node.personId, node]));
  const parentIds: string[] = [];
  const childIds: string[] = [];
  const partnerIds: string[] = [];

  for (const edge of graph.edges) {
    if (edge.kind === 'parent-child') {
      if (edge.to === personId) {
        parentIds.push(edge.from);
      } else if (edge.from === personId) {
        childIds.push(edge.to);
      }
    } else if (edge.from === personId) {
      partnerIds.push(edge.to);
    } else if (edge.to === personId) {
      partnerIds.push(edge.from);
    }
  }

  const toNodes = (ids: string[]): TreeGraphNode[] => {
    const seen = new Set<string>();
    const nodes: TreeGraphNode[] = [];
    for (const id of ids) {
      if (id === personId || seen.has(id)) {
        continue;
      }
      seen.add(id);
      const node = byId.get(id);
      if (node !== undefined) {
        nodes.push(node);
      }
    }
    return nodes;
  };

  return [
    { title: 'Родители', nodes: toNodes(parentIds) },
    { title: 'Дети', nodes: toNodes(childIds) },
    { title: 'Партнёры', nodes: toNodes(partnerIds) },
  ].filter((group) => group.nodes.length > 0);
}

function personFromGraphYears(graph: TreeGraph | null, personId: string): string {
  const center = graph?.nodes.find((node) => node.personId === personId);
  return center === undefined ? '' : formatNodeYears(center);
}

interface AddEventFormProps {
  treeId: string;
  personId: string;
  onCreated: (event: PersonEvent) => void;
  onCancel: () => void;
}

/** Форма добавления события: тип, исходная дата с точностью, место. */
function AddEventForm({ treeId, personId, onCreated, onCancel }: AddEventFormProps) {
  const [kind, setKind] = useState<string>('birth');
  const [raw, setRaw] = useState('');
  const [precision, setPrecision] = useState<string>('unknown');
  const [placeText, setPlaceText] = useState('');
  const [description, setDescription] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSaving(true);
    setError(null);
    try {
      const trimmedRaw = raw.trim();
      const date: EventDateInput | undefined =
        trimmedRaw === '' ? undefined : { raw: trimmedRaw, precision };
      const created = await createEvent(treeId, {
        kind,
        ...(date === undefined ? {} : { date }),
        ...(placeText.trim() === '' ? {} : { placeText: placeText.trim() }),
        ...(description.trim() === '' ? {} : { description: description.trim() }),
        participants: [{ personId, role: 'subject' }],
      });
      if (created === null) {
        setError('Сервер не вернул созданное событие.');
        return;
      }
      onCreated(created);
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось добавить событие.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form className="inline-form" onSubmit={(event) => void handleSubmit(event)}>
      <div className="form-grid">
        <label className="field">
          <span className="field-label">Тип события</span>
          <select value={kind} onChange={(event) => setKind(event.target.value)}>
            {EVENT_KIND_OPTIONS.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Дата</span>
          <input
            type="text"
            value={raw}
            onChange={(event) => setRaw(event.target.value)}
            placeholder="Например, 1868 или ок. 1900"
          />
        </label>

        <label className="field">
          <span className="field-label">Точность</span>
          <select
            value={precision}
            onChange={(event) => setPrecision(event.target.value)}
          >
            {PRECISION_OPTIONS.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Место</span>
          <input
            type="text"
            value={placeText}
            onChange={(event) => setPlaceText(event.target.value)}
            placeholder="Город, архив, уезд"
          />
        </label>

        <label className="field form-grid__wide">
          <span className="field-label">Описание</span>
          <textarea
            rows={2}
            value={description}
            onChange={(event) => setDescription(event.target.value)}
            placeholder="Что известно об этом событии"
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
          {saving ? 'Сохраняем…' : 'Сохранить событие'}
        </button>
        <button className="button button--ghost" type="button" onClick={onCancel}>
          Отмена
        </button>
      </div>
    </form>
  );
}

interface AddNameFormProps {
  personId: string;
  onSaved: () => Promise<void>;
  onCancel: () => void;
}

/** Форма добавления варианта имени. */
function AddNameForm({ personId, onSaved, onCancel }: AddNameFormProps) {
  const [kind, setKind] = useState<string>('married');
  const [given, setGiven] = useState('');
  const [surname, setSurname] = useState('');
  const [patronymic, setPatronymic] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (given.trim() === '' && surname.trim() === '') {
      setError('Введите имя или фамилию.');
      return;
    }

    setSaving(true);
    setError(null);
    try {
      const input: PersonNameInput = { kind };
      if (given.trim() !== '') {
        input.given = given.trim();
      }
      if (surname.trim() !== '') {
        input.surname = surname.trim();
      }
      if (patronymic.trim() !== '') {
        input.patronymic = patronymic.trim();
      }
      await addPersonName(personId, input);
      await onSaved();
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось добавить имя.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form className="inline-form" onSubmit={(event) => void handleSubmit(event)}>
      <div className="form-grid">
        <label className="field">
          <span className="field-label">Тип имени</span>
          <select value={kind} onChange={(event) => setKind(event.target.value)}>
            {NAME_KIND_OPTIONS.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Имя</span>
          <input
            type="text"
            value={given}
            onChange={(event) => setGiven(event.target.value)}
            placeholder="Имя"
          />
        </label>

        <label className="field">
          <span className="field-label">Фамилия</span>
          <input
            type="text"
            value={surname}
            onChange={(event) => setSurname(event.target.value)}
            placeholder="Фамилия"
          />
        </label>

        <label className="field">
          <span className="field-label">Отчество</span>
          <input
            type="text"
            value={patronymic}
            onChange={(event) => setPatronymic(event.target.value)}
            placeholder="Отчество"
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
          {saving ? 'Сохраняем…' : 'Сохранить имя'}
        </button>
        <button className="button button--ghost" type="button" onClick={onCancel}>
          Отмена
        </button>
      </div>
    </form>
  );
}

/** Карточка персоны: шапка, хронология событий и близкие родственники. */
export function PersonPage() {
  const { personId } = useParams<{ personId: string }>();
  const [person, setPerson] = useState<Person | null>(null);
  const [role, setRole] = useState<Role>('viewer');
  const [events, setEvents] = useState<PersonEvent[]>([]);
  const [graph, setGraph] = useState<TreeGraph | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [eventsError, setEventsError] = useState<string | null>(null);
  const [relativesError, setRelativesError] = useState<string | null>(null);
  const [notFound, setNotFound] = useState(false);
  const [tab, setTab] = useState<TabId>('info');
  const [eventFormOpen, setEventFormOpen] = useState(false);
  const [nameFormOpen, setNameFormOpen] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    if (personId === undefined) {
      setError('Не указан идентификатор персоны.');
      setLoading(false);
      return;
    }

    setLoading(true);
    setError(null);
    setEventsError(null);
    setRelativesError(null);
    setNotFound(false);
    setNotice(null);
    try {
      const loaded = await getPerson(personId);
      setPerson(loaded);

      const [eventsResult, graphResult, treeResult] = await Promise.allSettled([
        getPersonEvents(personId),
        loaded.treeId === undefined
          ? Promise.resolve(null)
          : fetchTreeGraph(loaded.treeId, personId, 1, 1),
        loaded.treeId === undefined ? Promise.resolve(null) : getTree(loaded.treeId),
      ]);

      if (treeResult.status === 'fulfilled' && treeResult.value !== null) {
        setRole(treeResult.value.role);
      } else {
        setRole('viewer');
      }

      if (eventsResult.status === 'fulfilled') {
        setEvents(eventsResult.value);
      } else {
        setEvents([]);
        setEventsError(
          humanErrorMessage(eventsResult.reason, 'Не удалось загрузить события персоны.'),
        );
      }

      if (graphResult.status === 'fulfilled') {
        setGraph(graphResult.value);
      } else {
        setGraph(null);
        setRelativesError(
          humanErrorMessage(graphResult.reason, 'Не удалось загрузить близких родственников.'),
        );
      }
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

  const relatives = useMemo(
    () => (graph === null || personId === undefined ? [] : buildRelativeGroups(graph, personId)),
    [graph, personId],
  );

  const refreshPerson = useCallback(async () => {
    if (personId === undefined) {
      return;
    }
    setPerson(await getPerson(personId));
  }, [personId]);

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

  const sortedEvents = sortEvents(events);
  const lifeDates = personFromGraphYears(graph, person.id) || personLifeDates(person);
  const treeLink = person.treeId === undefined ? null : `/trees/${person.treeId}`;
  const treeViewLink =
    person.treeId === undefined
      ? null
      : `/trees/${person.treeId}/tree?centerPersonId=${encodeURIComponent(person.id)}`;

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
            <span className="badge badge--soft">{sexLabel(person)}</span>
            {person.names.length > 1 && (
              <span className="badge badge--soft">
                Вариантов имени: {person.names.length}
              </span>
            )}
          </div>
        </div>
        <div className="page-actions">
          {treeViewLink !== null && (
            <Link className="button button--ghost" to={treeViewLink}>
              В дерево
            </Link>
          )}
          {person.treeId !== undefined && (
            <button
              className="button button--primary"
              type="button"
              onClick={() => {
                setEventFormOpen((value) => !value);
                setNameFormOpen(false);
              }}
            >
              Добавить событие
            </button>
          )}
          {person.treeId !== undefined && (
            <button
              className="button button--ghost"
              type="button"
              onClick={() => {
                setNameFormOpen((value) => !value);
                setEventFormOpen(false);
              }}
            >
              Добавить имя
            </button>
          )}
          {treeLink === null && (
            <Link className="button button--ghost" to="/trees">
              ← К деревьям
            </Link>
          )}
        </div>
      </header>

      {person.treeId !== undefined && <SearchPanel treeId={person.treeId} />}

      {notice !== null && (
        <p className="alert alert--info" role="status">
          {notice}
        </p>
      )}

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
          <div className="person-layout">
            <div className="person-main">
              <div className="section-header">
                <h2>Хронология</h2>
                <span className="count-badge">{sortedEvents.length}</span>
                {person.treeId !== undefined && (
                  <button
                    className="button button--ghost button--small section-header__action"
                    type="button"
                    aria-label="Добавить событие в хронологию"
                    onClick={() => {
                      setEventFormOpen((value) => !value);
                      setNameFormOpen(false);
                    }}
                  >
                    Добавить событие
                  </button>
                )}
              </div>

              {eventFormOpen && person.treeId !== undefined && (
                <AddEventForm
                  treeId={person.treeId}
                  personId={person.id}
                  onCreated={(created) => {
                    setEvents((current) => [...current, created]);
                    setEventFormOpen(false);
                    setNotice('Событие добавлено в хронологию.');
                  }}
                  onCancel={() => setEventFormOpen(false)}
                />
              )}

              {eventsError !== null && (
                <div className="alert alert--error" role="alert">
                  <p>{eventsError}</p>
                  <button className="button button--ghost" type="button" onClick={() => void load()}>
                    Повторить
                  </button>
                </div>
              )}

              {sortedEvents.length === 0 ? (
                <div className="empty-state">
                  <h3>Событий пока нет</h3>
                  <p>
                    Добавьте первое событие — рождение, брак или переезд, — и
                    хронология начнёт собираться.
                  </p>
                </div>
              ) : (
                <ol className="timeline">
                  {sortedEvents.map((event, index) => {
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

              <section className="names-block" aria-labelledby="names-title">
                <div className="section-header">
                  <h2 id="names-title">Имена</h2>
                  <span className="count-badge">{person.names.length}</span>
                  {person.treeId !== undefined && (
                    <button
                      className="button button--ghost button--small section-header__action"
                      type="button"
                      aria-label="Добавить имя персоны"
                      onClick={() => {
                        setNameFormOpen((value) => !value);
                        setEventFormOpen(false);
                      }}
                    >
                      Добавить имя
                    </button>
                  )}
                </div>

                {nameFormOpen && (
                  <AddNameForm
                    personId={person.id}
                    onSaved={async () => {
                      await refreshPerson();
                      setNameFormOpen(false);
                      setNotice('Вариант имени добавлен.');
                    }}
                    onCancel={() => setNameFormOpen(false)}
                  />
                )}

                {person.names.length === 0 ? (
                  <p className="muted">У персоны пока нет имени.</p>
                ) : (
                  <ul className="name-list">
                    {person.names.map((name, index) => (
                      <li className="name-row" key={name.id ?? `${name.fullText}-${index}`}>
                        <span className="name-row-text">
                          {name.fullText}
                          {name.isPreferred === true && (
                            <span className="badge badge--soft">Основное</span>
                          )}
                          <span className="badge badge--soft">{nameKindLabel(name)}</span>
                        </span>
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              {person.treeId !== undefined && (
                <AssertionsPanel
                  treeId={person.treeId}
                  personId={person.id}
                  role={role}
                />
              )}

              {person.notes !== undefined && person.notes !== null && person.notes !== '' && (
                <section className="notes">
                  <h2>Заметки</h2>
                  <p>{person.notes}</p>
                </section>
              )}
            </div>

            <aside className="person-side" aria-labelledby="relatives-title">
              <div className="side-card">
                <div className="section-header">
                  <h2 id="relatives-title">Близкие родственники</h2>
                </div>

                {relativesError !== null && (
                  <p className="alert alert--warning">{relativesError}</p>
                )}

                {relativesError === null && relatives.length === 0 && (
                  <p className="muted">
                    Связи с родителями, детьми и партнёрами пока не заданы.
                  </p>
                )}

                {relatives.map((group) => (
                  <section className="relative-group" key={group.title}>
                    <h3>{group.title}</h3>
                    <ul className="relative-list">
                      {group.nodes.map((node) => (
                        <li key={node.personId}>
                          <Link
                            className="relative-link"
                            to={`/persons/${encodeURIComponent(node.personId)}`}
                          >
                            <span className="avatar avatar--small" aria-hidden="true">
                              {node.display.trim() === '' ? '?' : node.display.charAt(0)}
                            </span>
                            <span className="relative-link-main">
                              <span className="relative-link-name">
                                {node.display.trim() === '' ? 'Имя неизвестно' : node.display}
                              </span>
                              <span className="relative-link-dates">
                                {formatNodeYears(node) || 'Годы неизвестны'}
                              </span>
                            </span>
                          </Link>
                        </li>
                      ))}
                    </ul>
                  </section>
                ))}
              </div>

              <div className="side-card side-card--muted">
                <h2>Действия</h2>
                <p className="muted">
                  Событие и вариант имени сохраняются в дерево и попадают в
                  историю изменений.
                </p>
                <div className="side-actions">
                  {treeViewLink !== null && (
                    <Link className="button button--ghost button--small" to={treeViewLink}>
                      Показать в дереве
                    </Link>
                  )}
                  {treeLink !== null && (
                    <Link className="button button--ghost button--small" to={treeLink}>
                      Страница дерева
                    </Link>
                  )}
                </div>
              </div>
            </aside>
          </div>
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
            <h2>Источники дерева</h2>
            <p>
              Архивы, источники и цитаты ведутся в разделе «Источники».
              Утверждения персоны и привязанные к ним цитаты — в блоке
              «Утверждения и доказательства» на вкладке «Информация».
            </p>
            {person.treeId !== undefined && (
              <Link
                className="button button--ghost"
                to={`/trees/${person.treeId}/sources`}
              >
                Открыть источники
              </Link>
            )}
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
            <h2>Документы и фотографии</h2>
            <p>
              Сканы документов, фотографии и аудиозаписи хранятся в галерее
              дерева; там же их можно привязать к персоне или событию.
            </p>
            {person.treeId !== undefined && (
              <Link
                className="button button--ghost"
                to={`/trees/${person.treeId}/media`}
              >
                Открыть документы
              </Link>
            )}
          </div>
        </section>
      )}
    </div>
  );
}
