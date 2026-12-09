import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { jsonResponse, requestUrl, stubFetch } from '../test/http';
import { TreeCanvasPage } from './TreeCanvasPage';

// В jsdom нет WebGL: сцена не должна даже пытаться загрузиться, страница
// обязана показать доступный fallback-список.
vi.mock('../tree/webgl', () => ({ canUseWebGL: () => false }));

const GRAPH_URL =
  '/api/v1/trees/tree-1/graph?centerPersonId=center-1&ancestorDepth=2&descendantDepth=2';
const GRAPH_URL_DEPTH_3 =
  '/api/v1/trees/tree-1/graph?centerPersonId=center-1&ancestorDepth=3&descendantDepth=3';

const NODES = [
  {
    personId: 'center-1',
    display: 'Иван Иванов',
    sex: 'male',
    birth: '1900-01-01',
    death: '1970-01-01',
  },
  {
    personId: 'spouse-2',
    display: 'Мария Иванова',
    sex: 'female',
    birth: '1905-01-01',
    death: null,
  },
  {
    personId: 'child-3',
    display: 'Сергей Иванов',
    sex: 'male',
    birth: '1930-01-01',
    death: null,
  },
];

const EDGES = [
  { kind: 'partner', from: 'center-1', to: 'spouse-2' },
  { kind: 'parent-child', from: 'center-1', to: 'child-3' },
];

function renderPage(path = '/trees/tree-1/tree?centerPersonId=center-1') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/trees/:treeId/tree" element={<TreeCanvasPage />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe('TreeCanvasPage', () => {
  it('показывает загрузку, пока граф не ответил', () => {
    stubFetch(() => new Promise<Response>(() => {}));

    renderPage();

    expect(screen.getByRole('status')).toHaveTextContent('Загружаем дерево…');
  });

  it('показывает ошибку загрузки графа', async () => {
    stubFetch((input) => {
      const url = requestUrl(input);
      if (url === GRAPH_URL) {
        return jsonResponse(
          { error: { code: 'forbidden', message: 'нет доступа к срезу' } },
          403,
        );
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('нет доступа к срезу');
    expect(screen.getByRole('button', { name: 'Повторить' })).toBeInTheDocument();
    expect(
      screen.getAllByRole('link', { name: /Назад к дереву/i }).length,
    ).toBeGreaterThan(0);
  });

  it('без WebGL показывает fallback-список персон и счётчик', async () => {
    const calls: string[] = [];
    stubFetch((input) => {
      const url = requestUrl(input);
      calls.push(url);
      if (url === GRAPH_URL) {
        return jsonResponse({ nodes: NODES, edges: EDGES, truncated: false });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    expect(await screen.findByRole('link', { name: /Иван Иванов/ })).toBeInTheDocument();
    expect(screen.getByText('Мария Иванова')).toBeInTheDocument();
    expect(screen.getByText('Сергей Иванов')).toBeInTheDocument();
    expect(screen.getByText(/показано 3 из 3/)).toBeInTheDocument();

    const centerLink = screen.getByRole('link', { name: /Иван Иванов/ });
    expect(centerLink).toHaveAttribute('href', '/persons/center-1');
    expect(screen.getByRole('link', { name: /Назад к дереву/i })).toHaveAttribute(
      'href',
      '/trees/tree-1',
    );
    expect(calls).toHaveLength(1);
    expect(calls[0]).toContain('ancestorDepth=2');
    expect(calls[0]).toContain('descendantDepth=2');
  });

  it('переключает глубину 2/3 и перезапрашивает граф', async () => {
    const calls: string[] = [];
    stubFetch((input) => {
      const url = requestUrl(input);
      calls.push(url);
      if (url === GRAPH_URL || url === GRAPH_URL_DEPTH_3) {
        return jsonResponse({ nodes: NODES, edges: EDGES, truncated: false });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();
    expect(await screen.findByRole('link', { name: /Иван Иванов/ })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '3 поколения' }));

    await waitFor(() => {
      expect(calls).toContain(GRAPH_URL_DEPTH_3);
    });
    expect(await screen.findByRole('link', { name: /Иван Иванов/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '3 поколения' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
  });

  it('показывает пустое состояние, если срез пуст', async () => {
    stubFetch((input) => {
      const url = requestUrl(input);
      if (url === GRAPH_URL) {
        return jsonResponse({ nodes: [], edges: [], truncated: false });
      }
      throw new Error(`Неожиданный запрос: ${url}`);
    });

    renderPage();

    expect(
      await screen.findByRole('heading', { name: 'В дереве пока нет персон' }),
    ).toBeInTheDocument();
  });
});
