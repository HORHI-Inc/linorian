import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import {
  addEvidence,
  createAssertion,
  getCitation,
  listAssertions,
  listCitations,
  listEvidence,
  listSources,
} from '../api/research';
import type {
  Assertion,
  AssertionEvidence,
  AssertionPredicate,
  AssertionStatus,
  Citation,
  EvidenceDirection,
  Role,
  Source,
} from '../api/types';
import { humanErrorMessage } from '../lib/errors';
import {
  ASSERTION_PREDICATE_LABELS,
  ASSERTION_PREDICATE_ORDER,
  ASSERTION_STATUS_LABELS,
  EVIDENCE_DIRECTION_LABELS,
  assertionDisplayText,
  assertionPredicateLabel,
  assertionStatusClass,
  assertionStatusLabel,
  availableAssertionStatuses,
  citationSummary,
  sourceDisplayName,
} from '../lib/research';

/** Может ли роль создавать и править утверждения (EP-007 §5). */
function canWorkWithAssertions(role: Role): boolean {
  return role === 'tree_admin' || role === 'editor' || role === 'researcher';
}

interface AddAssertionFormProps {
  treeId: string;
  personId: string;
  role: Role;
  onCreated: (assertion: Assertion) => void;
  onCancel: () => void;
}

/** Форма добавления утверждения: предикат, текст значения и статус. */
function AddAssertionForm({
  treeId,
  personId,
  role,
  onCreated,
  onCancel,
}: AddAssertionFormProps) {
  const statuses = availableAssertionStatuses(role);
  const [predicate, setPredicate] = useState<AssertionPredicate>('birth');
  const [text, setText] = useState('');
  const [status, setStatus] = useState<AssertionStatus>(statuses[0] ?? 'unverified');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = text.trim();
    if (value === '') {
      setError('Введите значение утверждения.');
      return;
    }

    setSaving(true);
    setError(null);
    try {
      const created = await createAssertion(treeId, {
        subjectType: 'person',
        subjectId: personId,
        predicate,
        value: { text: value },
        displayText: value,
        status,
      });
      onCreated(created);
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось добавить утверждение.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form className="inline-form" onSubmit={(event) => void handleSubmit(event)}>
      <div className="form-grid">
        <label className="field">
          <span className="field-label">Предикат</span>
          <select
            value={predicate}
            onChange={(event) => setPredicate(event.target.value as AssertionPredicate)}
          >
            {ASSERTION_PREDICATE_ORDER.map((item) => (
              <option key={item} value={item}>
                {ASSERTION_PREDICATE_LABELS[item]}
              </option>
            ))}
          </select>
        </label>

        <label className="field form-grid__wide">
          <span className="field-label">Значение</span>
          <textarea
            rows={2}
            value={text}
            onChange={(event) => setText(event.target.value)}
            placeholder="Например: 1868 год, Царское Село"
          />
        </label>

        <label className="field">
          <span className="field-label">Статус</span>
          <select
            value={status}
            onChange={(event) => setStatus(event.target.value as AssertionStatus)}
          >
            {statuses.map((item) => (
              <option key={item} value={item}>
                {ASSERTION_STATUS_LABELS[item]}
              </option>
            ))}
          </select>
        </label>
      </div>

      {role === 'researcher' && (
        <p className="muted form-hint">
          Статусы «Подтверждено», «Спорно» и «Опровергнуто» выставляет редактор
          или администратор дерева.
        </p>
      )}

      {error !== null && (
        <p className="alert alert--error" role="alert">
          {error}
        </p>
      )}

      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={saving}>
          {saving ? 'Сохраняем…' : 'Сохранить утверждение'}
        </button>
        <button className="button button--ghost" type="button" onClick={onCancel}>
          Отмена
        </button>
      </div>
    </form>
  );
}

interface EvidenceFormProps {
  assertionId: string;
  sources: readonly Source[];
  sourcesHref: string;
  onAdded: (evidence: AssertionEvidence, citation: Citation | null) => void;
  onCancel: () => void;
}

/** Форма привязки цитаты к утверждению: источник, цитата и направление. */
function EvidenceForm({
  assertionId,
  sources,
  sourcesHref,
  onAdded,
  onCancel,
}: EvidenceFormProps) {
  const [sourceId, setSourceId] = useState(sources[0]?.id ?? '');
  const [citations, setCitations] = useState<Citation[]>([]);
  const [citationId, setCitationId] = useState('');
  const [direction, setDirection] = useState<EvidenceDirection>('supports');
  const [note, setNote] = useState('');
  const [loading, setLoading] = useState(sourceId !== '');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (sourceId === '') {
      setCitations([]);
      setCitationId('');
      setLoading(false);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError(null);
    listCitations(sourceId)
      .then((items) => {
        if (cancelled) {
          return;
        }
        setCitations(items);
        setCitationId(items[0]?.id ?? '');
      })
      .catch((cause: unknown) => {
        if (!cancelled) {
          setCitations([]);
          setCitationId('');
          setError(humanErrorMessage(cause, 'Не удалось загрузить цитаты источника.'));
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [sourceId]);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (citationId === '') {
      setError('Выберите цитату источника.');
      return;
    }

    setSaving(true);
    setError(null);
    try {
      const evidence = await addEvidence(assertionId, {
        citationId,
        direction,
        note: note.trim(),
      });
      onAdded(evidence, citations.find((citation) => citation.id === citationId) ?? null);
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось привязать цитату.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form
      className="evidence-form"
      aria-label="Привязка цитаты"
      onSubmit={(event) => void handleSubmit(event)}
    >
      <div className="form-grid">
        <label className="field">
          <span className="field-label">Источник</span>
          <select
            value={sourceId}
            onChange={(event) => setSourceId(event.target.value)}
          >
            {sources.map((source) => (
              <option key={source.id} value={source.id}>
                {sourceDisplayName(source)}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Цитата</span>
          <select
            value={citationId}
            onChange={(event) => setCitationId(event.target.value)}
            disabled={loading || citations.length === 0}
          >
            {citations.length === 0 && (
              <option value="">
                {loading ? 'Загружаем цитаты…' : 'Цитат нет'}
              </option>
            )}
            {citations.map((citation) => (
              <option key={citation.id} value={citation.id}>
                {citationSummary(citation)}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span className="field-label">Направление</span>
          <select
            value={direction}
            onChange={(event) => setDirection(event.target.value as EvidenceDirection)}
          >
            <option value="supports">{EVIDENCE_DIRECTION_LABELS.supports}</option>
            <option value="refutes">{EVIDENCE_DIRECTION_LABELS.refutes}</option>
          </select>
        </label>

        <label className="field form-grid__wide">
          <span className="field-label">Примечание</span>
          <input
            type="text"
            value={note}
            onChange={(event) => setNote(event.target.value)}
            placeholder="Необязательно: почему цитата относится к утверждению"
          />
        </label>
      </div>

      {!loading && citations.length === 0 && (
        <p className="muted">
          У источника пока нет цитат. <Link to={sourcesHref}>Откройте источники</Link>{' '}
          и добавьте цитату.
        </p>
      )}

      {error !== null && (
        <p className="alert alert--error" role="alert">
          {error}
        </p>
      )}

      <div className="form-actions">
        <button
          className="button button--primary button--small"
          type="submit"
          disabled={saving || citationId === ''}
        >
          {saving ? 'Привязываем…' : 'Привязать цитату'}
        </button>
        <button className="button button--ghost button--small" type="button" onClick={onCancel}>
          Отмена
        </button>
      </div>
    </form>
  );
}

interface AssertionsPanelProps {
  treeId: string;
  personId: string;
  role: Role;
}

/**
 * Блок «Утверждения и доказательства» карточки персоны.
 *
 * Список утверждений персоны, добавление нового (предикат, текст значения,
 * статус) и привязка цитат источника в направлении supports/refutes. Статусы,
 * закрывающие вопрос об истинности, доступны только editor и tree_admin:
 * researcher видит только открытые статусы.
 */
export function AssertionsPanel({ treeId, personId, role }: AssertionsPanelProps) {
  const [assertions, setAssertions] = useState<Assertion[]>([]);
  const [evidence, setEvidence] = useState<Record<string, AssertionEvidence[]>>({});
  const [citations, setCitations] = useState<Record<string, Citation>>({});
  const [sources, setSources] = useState<Source[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [evidenceError, setEvidenceError] = useState<string | null>(null);
  const [formOpen, setFormOpen] = useState(false);
  const [evidenceOpenFor, setEvidenceOpenFor] = useState<string | null>(null);

  const sourcesHref = `/trees/${encodeURIComponent(treeId)}/sources`;
  const canWork = canWorkWithAssertions(role);

  const loadEvidence = useCallback(async (items: Assertion[]) => {
    if (items.length === 0) {
      setEvidence({});
      setEvidenceError(null);
      return;
    }

    const results = await Promise.allSettled(items.map((item) => listEvidence(item.id)));
    const nextEvidence: Record<string, AssertionEvidence[]> = {};
    let failed = false;
    items.forEach((item, index) => {
      const result = results[index];
      if (result.status === 'fulfilled') {
        nextEvidence[item.id] = result.value;
      } else {
        nextEvidence[item.id] = [];
        failed = true;
      }
    });
    setEvidence(nextEvidence);

    const citationIds = Array.from(
      new Set(
        Object.values(nextEvidence)
          .flat()
          .map((item) => item.citationId),
      ),
    );
    const citationResults = await Promise.allSettled(
      citationIds.map((citationId) => getCitation(citationId)),
    );
    const nextCitations: Record<string, Citation> = {};
    citationResults.forEach((result) => {
      if (result.status === 'fulfilled') {
        nextCitations[result.value.id] = result.value;
      }
    });
    setCitations(nextCitations);
    setEvidenceError(failed ? 'Не удалось загрузить часть доказательств.' : null);
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [assertionsResult, sourcesResult] = await Promise.allSettled([
        listAssertions(treeId, 'person', personId),
        listSources(treeId),
      ]);

      if (assertionsResult.status === 'rejected') {
        setAssertions([]);
        setEvidence({});
        setError(humanErrorMessage(assertionsResult.reason, 'Не удалось загрузить утверждения.'));
        return;
      }

      setAssertions(assertionsResult.value);
      setSources(sourcesResult.status === 'fulfilled' ? sourcesResult.value : []);
      await loadEvidence(assertionsResult.value);
    } finally {
      setLoading(false);
    }
  }, [treeId, personId, loadEvidence]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <section className="assertions-block" aria-labelledby="assertions-title">
      <div className="section-header">
        <h2 id="assertions-title">Утверждения и доказательства</h2>
        <span className="count-badge">{assertions.length}</span>
        {canWork && !loading && (
          <button
            className="button button--ghost button--small section-header__action"
            type="button"
            onClick={() => setFormOpen((value) => !value)}
          >
            Добавить утверждение
          </button>
        )}
      </div>

      <p className="muted">
        Утверждение — это версия факта, а не сам факт: у него есть статус и
        ссылки на цитаты, которые его подтверждают или опровергают.
      </p>

      {loading && (
        <p className="state" role="status">
          Загружаем утверждения…
        </p>
      )}

      {!loading && error !== null && (
        <div className="alert alert--error" role="alert">
          <p>{error}</p>
          <button className="button button--ghost button--small" type="button" onClick={() => void load()}>
            Повторить
          </button>
        </div>
      )}

      {formOpen && canWork && (
        <AddAssertionForm
          treeId={treeId}
          personId={personId}
          role={role}
          onCreated={(created) => {
            setAssertions((current) => [...current, created]);
            setFormOpen(false);
          }}
          onCancel={() => setFormOpen(false)}
        />
      )}

      {!loading && error === null && assertions.length === 0 && (
        <div className="empty-state">
          <h3>Утверждений пока нет</h3>
          <p>
            Добавьте первое утверждение — например, о дате рождения — и
            привяжите к нему цитаты из источников.
          </p>
        </div>
      )}

      {!loading && error === null && assertions.length > 0 && (
        <ul className="assertion-list">
          {assertions.map((assertion) => {
            const items = evidence[assertion.id] ?? [];
            const evidenceOpen = evidenceOpenFor === assertion.id;
            return (
              <li className="assertion-card" key={assertion.id}>
                <div className="assertion-head">
                  <span className={`badge ${assertionStatusClass(assertion)}`}>
                    {assertionStatusLabel(assertion)}
                  </span>
                  <h3>{assertionPredicateLabel(assertion)}</h3>
                  <span className="muted assertion-version">v{assertion.version}</span>
                </div>

                <p className="assertion-text">{assertionDisplayText(assertion)}</p>

                <div className="assertion-evidence">
                  <div className="section-header section-header--compact">
                    <h4>Доказательства</h4>
                    <span className="count-badge">{items.length}</span>
                    {canWork && (
                      <button
                        className="button button--ghost button--small section-header__action"
                        type="button"
                        onClick={() => setEvidenceOpenFor(evidenceOpen ? null : assertion.id)}
                      >
                        Привязать цитату
                      </button>
                    )}
                  </div>

                  {items.length === 0 ? (
                    <p className="muted">Цитаты к утверждению не привязаны.</p>
                  ) : (
                    <ul className="evidence-list">
                      {items.map((item) => {
                        const citation = citations[item.citationId];
                        const source =
                          citation === undefined
                            ? undefined
                            : sources.find((candidate) => candidate.id === citation.sourceId);
                        return (
                          <li className="evidence-row" key={`${item.citationId}-${item.direction}`}>
                            <span className={`badge badge--evidence-${item.direction}`}>
                              {EVIDENCE_DIRECTION_LABELS[item.direction]}
                            </span>
                            <span className="evidence-text">
                              {citation === undefined
                                ? 'Цитата недоступна'
                                : citationSummary(citation)}
                            </span>
                            {citation !== undefined && (
                              <Link
                                className="evidence-source"
                                to={`/sources/${encodeURIComponent(citation.sourceId)}`}
                              >
                                {source === undefined ? 'К источнику' : sourceDisplayName(source)}
                              </Link>
                            )}
                          </li>
                        );
                      })}
                    </ul>
                  )}

                  {evidenceError !== null && (
                    <p className="muted" role="status">
                      {evidenceError}
                    </p>
                  )}

                  {evidenceOpen && canWork && sources.length > 0 && (
                    <EvidenceForm
                      assertionId={assertion.id}
                      sources={sources}
                      sourcesHref={sourcesHref}
                      onAdded={(created, citation) => {
                        setEvidence((current) => ({
                          ...current,
                          [assertion.id]: [...(current[assertion.id] ?? []), created],
                        }));
                        if (citation !== null) {
                          setCitations((current) => ({
                            ...current,
                            [citation.id]: citation,
                          }));
                        }
                        setEvidenceOpenFor(null);
                      }}
                      onCancel={() => setEvidenceOpenFor(null)}
                    />
                  )}

                  {evidenceOpen && canWork && sources.length === 0 && (
                    <p className="muted">
                      В дереве пока нет источников. <Link to={sourcesHref}>Добавьте источник</Link>,
                      затем цитату — и её можно будет привязать.
                    </p>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
