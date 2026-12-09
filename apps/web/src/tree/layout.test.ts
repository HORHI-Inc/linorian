import { describe, expect, it } from 'vitest';
import type { TreeGraph, TreeGraphEdge, TreeGraphNode } from './graph';
import {
  CARD_HEIGHT,
  CARD_WIDTH,
  COLUMN_GAP,
  MAX_RENDER_NODES,
  ROW_GAP,
  generationColor,
  layoutGraph,
} from './layout';

function node(
  personId: string,
  display = personId,
  birth: string | null = null,
  death: string | null = null,
): TreeGraphNode {
  return { personId, display, sex: 'unknown', birth, death };
}

function graph(
  nodes: TreeGraphNode[],
  edges: Array<[TreeGraphEdge['kind'], string, string]>,
): TreeGraph {
  return {
    nodes,
    edges: edges.map(([kind, from, to]) => ({ kind, from, to })),
    truncated: false,
  };
}

const COLUMN = CARD_WIDTH + COLUMN_GAP;

describe('layoutGraph', () => {
  it('ставит центр в 0, предков и потомков по колонкам, супругов рядом', () => {
    const data = graph(
      [
        node('center', 'Иван Иванов', '1900-01-01', '1970-02-02'),
        node('spouse', 'Мария Иванова', '1905-03-03', null),
        node('father', 'Пётр Иванов', '1870-01-01', '1940-01-01'),
        node('mother', 'Анна Иванова', '1875-01-01', '1950-01-01'),
        node('child', 'Сергей Иванов', '1930-01-01', null),
        node('grandchild', 'Олег Иванов', '1955-01-01', null),
      ],
      [
        ['partner', 'father', 'mother'],
        ['parent-child', 'father', 'center'],
        ['parent-child', 'mother', 'center'],
        ['partner', 'center', 'spouse'],
        ['parent-child', 'center', 'child'],
        ['parent-child', 'child', 'grandchild'],
      ],
    );

    const layout = layoutGraph(data, { centerPersonId: 'center' });
    const card = (id: string) => layout.nodes.find((item) => item.personId === id);

    const center = card('center');
    const spouse = card('spouse');
    const father = card('father');
    const mother = card('mother');
    const child = card('child');
    const grandchild = card('grandchild');

    expect(center).toBeDefined();
    expect(spouse).toBeDefined();
    expect(father).toBeDefined();
    expect(mother).toBeDefined();
    expect(child).toBeDefined();
    expect(grandchild).toBeDefined();

    expect(center?.x).toBe(0);
    expect(center?.y).toBe(0);
    expect(center?.isCenter).toBe(true);
    expect(center?.generation).toBe(0);
    expect(center?.width).toBe(CARD_WIDTH);
    expect(center?.height).toBe(CARD_HEIGHT);

    // Супруги делят поколение и стоят соседними строками.
    expect(spouse?.generation).toBe(0);
    expect(spouse?.x).toBe(center?.x);
    expect(Math.abs((spouse?.y ?? 0) - (center?.y ?? 0))).toBe(CARD_HEIGHT + ROW_GAP);

    // Предки — в отрицательной колонке, потомки — в положительной.
    expect(father?.generation).toBe(-1);
    expect(mother?.generation).toBe(-1);
    expect(father?.x).toBe(-COLUMN);
    expect(mother?.x).toBe(-COLUMN);
    expect(Math.abs((father?.y ?? 0) - (mother?.y ?? 0))).toBe(CARD_HEIGHT + ROW_GAP);

    expect(child?.generation).toBe(1);
    expect(child?.x).toBe(COLUMN);
    expect(grandchild?.generation).toBe(2);
    expect(grandchild?.x).toBe(COLUMN * 2);

    // Все рёбра между отрисованными узлами сохранены.
    expect(layout.edges).toHaveLength(6);
    expect(layout.ancestorGenerations).toBe(1);
    expect(layout.descendantGenerations).toBe(2);
    expect(layout.shown).toBe(6);
    expect(layout.total).toBe(6);
    expect(layout.truncated).toBe(false);
    expect(layout.bounds.width).toBeGreaterThan(0);
    expect(layout.bounds.minX).toBeLessThanOrEqual((father?.x ?? 0) - CARD_WIDTH / 2);
    expect(layout.bounds.maxY).toBeGreaterThanOrEqual((grandchild?.y ?? 0) + CARD_HEIGHT / 2);
  });

  it('цвет поколения различает центр, предков и потомков', () => {
    expect(generationColor(0)).not.toBe(generationColor(-1));
    expect(generationColor(-1)).not.toBe(generationColor(1));
    expect(generationColor(-1)).toBe(generationColor(-1));
  });

  it('разрывает цикл и не дублирует карточки', () => {
    const data = graph(
      [node('a'), node('b'), node('c')],
      [
        ['parent-child', 'a', 'b'],
        ['parent-child', 'b', 'c'],
        ['parent-child', 'c', 'a'],
        ['partner', 'a', 'b'],
      ],
    );

    const layout = layoutGraph(data, { centerPersonId: 'a' });

    expect(layout.nodes).toHaveLength(3);
    expect(new Set(layout.nodes.map((item) => item.personId)).size).toBe(3);
    for (const item of layout.nodes) {
      expect(Number.isFinite(item.x)).toBe(true);
      expect(Number.isFinite(item.y)).toBe(true);
    }
    expect(layout.edges.length).toBeGreaterThanOrEqual(3);
    // Ребро c → a делает c родителем центра, поэтому одно поколение предков
    // всё же есть; важно, что цикл не раздувает сцену и не зацикливает обход.
    expect(layout.ancestorGenerations).toBe(1);
    expect(layout.descendantGenerations).toBe(0);
  });

  it('ограничивает рендер 500 узлами, сохраняя центр', () => {
    const nodes: TreeGraphNode[] = [];
    const edges: Array<[TreeGraphEdge['kind'], string, string]> = [];
    for (let index = 0; index < 600; index += 1) {
      const id = `p${String(index).padStart(4, '0')}`;
      nodes.push(node(id));
      if (index > 0) {
        edges.push(['parent-child', `p${String(index - 1).padStart(4, '0')}`, id]);
      }
    }

    const layout = layoutGraph(graph(nodes, edges), { centerPersonId: 'p0000' });

    expect(layout.nodes).toHaveLength(MAX_RENDER_NODES);
    expect(layout.shown).toBe(MAX_RENDER_NODES);
    expect(layout.total).toBe(600);
    expect(layout.truncated).toBe(true);
    expect(layout.nodes.some((item) => item.personId === 'p0000')).toBe(true);
    expect(layout.bounds.width).toBeGreaterThan(0);
  });

  it('выносит изоляты отдельной полосой и склеивает изолированную пару', () => {
    const data = graph(
      [node('center'), node('lonely'), node('husband'), node('wife')],
      [['partner', 'husband', 'wife']],
    );

    const layout = layoutGraph(data, { centerPersonId: 'center' });
    const card = (id: string) => layout.nodes.find((item) => item.personId === id);

    const center = card('center');
    const lonely = card('lonely');
    const husband = card('husband');
    const wife = card('wife');

    expect(center?.detached).toBe(false);
    expect(center?.x).toBe(0);
    expect(center?.y).toBe(0);

    expect(lonely?.detached).toBe(true);
    expect(husband?.detached).toBe(true);
    expect(wife?.detached).toBe(true);
    expect(lonely?.y).toBeGreaterThan((center?.y ?? 0) + CARD_HEIGHT);
    expect(husband?.x).toBe(wife?.x);
    expect(Math.abs((husband?.y ?? 0) - (wife?.y ?? 0))).toBe(CARD_HEIGHT + ROW_GAP);
    expect(new Set(layout.nodes.map((item) => item.personId)).size).toBe(4);
  });

  it('детерминирована и переживает пустой граф', () => {
    const data = graph(
      [node('b'), node('a'), node('c')],
      [
        ['parent-child', 'a', 'c'],
        ['partner', 'a', 'b'],
      ],
    );

    const first = layoutGraph(data, { centerPersonId: 'a' });
    const second = layoutGraph(data, { centerPersonId: 'a' });
    expect(second).toEqual(first);

    const empty = layoutGraph({ nodes: [], edges: [], truncated: false });
    expect(empty.nodes).toHaveLength(0);
    expect(empty.shown).toBe(0);
    expect(empty.bounds).toEqual({ minX: 0, minY: 0, maxX: 0, maxY: 0, width: 0, height: 0 });
  });
});
