import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { createTree, listTrees } from '../api/client';
import type { Tree } from '../api/types';
import { humanErrorMessage } from '../lib/errors';

/** Список деревьев пользователя и создание нового дерева. */
export function TreesPage() {
  const [trees, setTrees] = useState<Tree[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [name, setName] = useState('');
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState<string | null>(null);

  const loadTrees = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setTrees(await listTrees());
    } catch (cause) {
      setError(humanErrorMessage(cause, 'Не удалось загрузить деревья.'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadTrees();
  }, [loadTrees]);

  async function handleCreate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = name.trim();
    if (trimmed === '') {
      setCreateError('Введите название дерева.');
      return;
    }

    setCreating(true);
    setCreateError(null);
    try {
      const tree = await createTree(trimmed);
      setTrees((current) => [...current, tree]);
      setName('');
    } catch (cause) {
      setCreateError(humanErrorMessage(cause, 'Не удалось создать дерево.'));
    } finally {
      setCreating(false);
    }
  }

  return (
    <div className="page">
      <header className="page-header">
        <div>
          <p className="eyebrow">Генеалогия</p>
          <h1>Мои деревья</h1>
          <p className="page-lead">
            Каждое дерево — отдельный мир персон, семей и событий. Выберите
            дерево, чтобы продолжить исследование.
          </p>
        </div>
      </header>

      <section className="create-card" aria-labelledby="create-tree-title">
        <div>
          <h2 id="create-tree-title">Новое дерево</h2>
          <p className="muted">
            Назовите дерево так, как вам удобно искать его в списке.
          </p>
        </div>
        <form className="create-form" onSubmit={handleCreate}>
          <label className="field field--inline">
            <span className="field-label">Название дерева</span>
            <input
              type="text"
              name="treeName"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder="Например, «Романовы»"
              maxLength={160}
            />
          </label>
          <button className="button button--primary" type="submit" disabled={creating}>
            {creating ? 'Создаём…' : 'Создать дерево'}
          </button>
        </form>
        {createError !== null && (
          <p className="alert alert--error" role="alert">
            {createError}
          </p>
        )}
      </section>

      <section aria-labelledby="trees-title">
        <div className="section-header">
          <h2 id="trees-title">Деревья</h2>
          {!loading && error === null && (
            <span className="count-badge">{trees.length}</span>
          )}
        </div>

        {loading && (
          <p className="state" role="status">
            Загружаем деревья…
          </p>
        )}

        {!loading && error !== null && (
          <div className="alert alert--error" role="alert">
            <p>{error}</p>
            <button className="button button--ghost" type="button" onClick={() => void loadTrees()}>
              Повторить
            </button>
          </div>
        )}

        {!loading && error === null && trees.length === 0 && (
          <div className="empty-state">
            <h3>Пока ни одного дерева</h3>
            <p>Создайте первое дерево — с него начнётся ваша семейная история.</p>
          </div>
        )}

        {!loading && error === null && trees.length > 0 && (
          <ul className="tree-grid">
            {trees.map((tree) => (
              <li className="tree-card" key={tree.id}>
                <div className="tree-card-head">
                  <h3>{tree.name}</h3>
                  <span className="badge badge--soft">
                    {tree.visibility === 'public' ? 'Публичное' : 'Приватное'}
                  </span>
                </div>
                <p className="muted">
                  {tree.visibility === 'public'
                    ? 'Дерево доступно для публичного просмотра.'
                    : 'Дерево видно только участникам.'}
                </p>
                <Link className="button button--ghost" to={`/trees/${tree.id}`}>
                  Перейти к дереву
                </Link>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
