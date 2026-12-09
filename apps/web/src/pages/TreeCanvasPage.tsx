import { Suspense, lazy, useCallback, useEffect, useMemo, useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { listPersons } from '../api/client';
import { humanErrorMessage } from '../lib/errors';
import { fetchTreeGraph, formatNodeYears } from '../tree/graph';
import type { TreeGraph } from '../tree/graph';
import { layoutGraph } from '../tree/layout';
import type { TreeLayout } from '../tree/layout';
import { canUseWebGL } from '../tree/webgl';

/**
 * Страница интерактивного дерева: срез графа вокруг центральной персоны.
 *
 * Данные — `GET /trees/{treeId}/graph` с глубиной предков и потомков 2 или 3.
 * При наличии WebGL сцена грузится лениво (PixiJS), иначе — в jsdom или
 * браузере без WebGL — показывается доступный fallback-список персон.
 */

const TreeCanvas = lazy(() => import('../tree/TreeCanvas'));

type Depth = 2 | 3;

function initials(display: string): string {
  const trimmed = display.trim();
  if (trimmed === '') {
    return '?';
  }
  return trimmed
    .split(/\s+/)
    .filter((part) => part !== '')
    .slice(0, 2)
    .map((part) => part.charAt(0).toLocaleUpperCase('ru-RU'))
    .join('');
}

function TreeFallbackList({ layout }: { layout: TreeLayout }) {
  return (
    <section aria-labelledby="tree-slice-title">
      <div className="section-header">
        <h2 id="tree-slice-title">Персоны среза</h2>
        <span className="count-badge">{layout.shown}</span>
      </div>
      <p className="muted">
        Canvas/WebGL недоступен — показываем список доступных персон. Клик по
        строке открывает карточку.
      </p>
      <ul className="person-list">
        {layout.nodes.map((card) => (
          <li key={card.personId}>
            <Link
              className="person-row"
              to={`/persons/${encodeURIComponent(card.personId)}`}
            >
              <span className="avatar avatar--small" aria-hidden="true">
                {initials(card.display)}
              </span>
              <span className="person-row-main">
                <span className="person-row-name">
                  {card.display.trim() === '' ? 'Имя неизвестно' : card.display}
                  {card.isCenter ? ' · центр' : ''}
                </span>
                <span className="person-row-dates">
                  {formatNodeYears(card) || 'Даты неизвестны'}
                </span>
              </span>
              <span className="person-row-arrow" aria-hidden="true">
                →
              </span>
            </Link>
          </li>
        ))}
      </ul>
      <p className="muted" role="status">
        показано {layout.shown} из {layout.total}
        {layout.truncated ? ' · срез обрезан' : ''}
      </p>
    </section>
  );
}

export function TreeCanvasPage() {
  const { treeId } = useParams<{ treeId: string }>();
  const [searchParams] = useSearchParams();
  const centerParam = searchParams.get('centerPersonId');

  const [depth, setDepth] = useState<Depth>(2);
  const [graph, setGraph] = useState<TreeGraph | null>(null);
  const [centerPersonId, setCenterPersonId] = useState<string | null>(centerParam);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);
  const [canvasUnavailable, setCanvasUnavailable] = useState(false);
  const [webglAvailable] = useState(() => canUseWebGL());

  useEffect(() => {
    if (treeId === undefined) {
      setError('Не указан идентификатор дерева.');
      setLoading(false);
      return;
    }

    const controller = new AbortController();
    const load = async (): Promise<void> => {
      setLoading(true);
      setError(null);
      try {
        let center = centerParam;
        if (center === null) {
          const persons = await listPersons(treeId);
          center = persons[0]?.id ?? null;
        }
        if (controller.signal.aborted) {
          return;
        }
        if (center === null) {
          setCenterPersonId(null);
          setGraph(null);
          return;
        }
        setCenterPersonId(center);
        const data = await fetchTreeGraph(
          treeId,
          center,
          depth,
          depth,
          controller.signal,
        );
        if (controller.signal.aborted) {
          return;
        }
        setGraph(data);
      } catch (cause) {
        if (controller.signal.aborted) {
          return;
        }
        setGraph(null);
        setError(humanErrorMessage(cause, 'Не удалось загрузить срез дерева.'));
      } finally {
        if (!controller.signal.aborted) {
          setLoading(false);
        }
      }
    };
    void load();

    return () => {
      controller.abort();
    };
  }, [treeId, centerParam, depth, reloadKey]);

  const layout = useMemo(
    () =>
      graph === null
        ? null
        : layoutGraph(graph, { centerPersonId: centerPersonId ?? undefined }),
    [graph, centerPersonId],
  );
  const centerCard = layout?.nodes.find((card) => card.isCenter);
  const isEmpty = !loading && error === null && (graph === null || graph.nodes.length === 0);
  const handleCanvasUnavailable = useCallback(() => {
    setCanvasUnavailable(true);
  }, []);

  return (
    <div className="page">
      <nav className="breadcrumbs" aria-label="Навигационная цепочка">
        <Link to="/trees">Мои деревья</Link>
        <span aria-hidden="true">/</span>
        <Link to={`/trees/${treeId ?? ''}`}>Дерево</Link>
        <span aria-hidden="true">/</span>
        <span>Вид дерева</span>
      </nav>

      <header className="page-header page-header--split">
        <div>
          <p className="eyebrow">Дерево</p>
          <h1>Вид дерева</h1>
          <p className="muted">
            {centerCard === undefined
              ? 'Срез вокруг выбранной персоны: предки и потомки.'
              : `Центр среза: ${centerCard.display.trim() === '' ? 'имя неизвестно' : centerCard.display}.`}
          </p>
        </div>
        <div className="page-actions">
          <Link className="button button--ghost" to={`/trees/${treeId ?? ''}`}>
            ← Назад к дереву
          </Link>
        </div>
      </header>

      <div className="page-actions" role="group" aria-label="Глубина среза">
        <span className="muted">Глубина:</span>
        <button
          className={`button button--small ${depth === 2 ? 'button--primary' : 'button--ghost'}`}
          type="button"
          aria-pressed={depth === 2}
          onClick={() => setDepth(2)}
        >
          2 поколения
        </button>
        <button
          className={`button button--small ${depth === 3 ? 'button--primary' : 'button--ghost'}`}
          type="button"
          aria-pressed={depth === 3}
          onClick={() => setDepth(3)}
        >
          3 поколения
        </button>
      </div>

      {loading && (
        <p className="state" role="status">
          Загружаем дерево…
        </p>
      )}

      {!loading && error !== null && (
        <div className="alert alert--error" role="alert">
          <p>{error}</p>
          <div className="alert-actions">
            <button
              className="button button--ghost"
              type="button"
              onClick={() => setReloadKey((value) => value + 1)}
            >
              Повторить
            </button>
            <Link className="button button--ghost" to={`/trees/${treeId ?? ''}`}>
              ← Назад к дереву
            </Link>
          </div>
        </div>
      )}

      {isEmpty && (
        <div className="empty-state">
          <h2>В дереве пока нет персон</h2>
          <p>
            Срезу нечего показать: добавьте первую персону в дерево, и вид
            дерева построится вокруг неё.
          </p>
          <Link className="button button--ghost" to={`/trees/${treeId ?? ''}`}>
            ← Назад к дереву
          </Link>
        </div>
      )}

      {!loading && error === null && layout !== null && layout.nodes.length > 0 && (
        <section aria-label="Дерево">
          {layout.truncated && (
            <p className="alert alert--warning" role="status">
              Показано {layout.shown} из {layout.total}: срез дерева обрезан
              лимитом.
            </p>
          )}

          {webglAvailable && !canvasUnavailable ? (
            <Suspense
              fallback={
                <p className="state" role="status">
                  Загружаем сцену…
                </p>
              }
            >
              <TreeCanvas layout={layout} onUnavailable={handleCanvasUnavailable} />
            </Suspense>
          ) : (
            <TreeFallbackList layout={layout} />
          )}
        </section>
      )}
    </div>
  );
}
