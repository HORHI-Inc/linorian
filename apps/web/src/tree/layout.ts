import type { GraphEdgeKind, TreeGraph, TreeGraphNode } from './graph';

/**
 * Раскладка среза генеалогического графа для Canvas.
 *
 * Оси: `x` — поколение (глубина от центра), `y` — порядок внутри поколения.
 * Центральная персона стоит в точке (0, 0); предки уходят влево (x < 0),
 * потомки — вправо (x > 0), супруги делят поколение и стоят соседними
 * строками. Функция чистая: не трогает DOM, PixiJS и API, поэтому её
 * поведение проверяется юнит-тестами.
 */

/** Жёсткий лимит узлов, которые вообще попадают в сцену. */
export const MAX_RENDER_NODES = 500;

/** Размер карточки в мировых координатах сцены. */
export const CARD_WIDTH = 184;
export const CARD_HEIGHT = 64;

/** Горизонтальный зазор между поколениями. */
export const COLUMN_GAP = 72;
/** Зазор между карточками супругов внутри одной группы. */
export const ROW_GAP = 12;
/** Зазор между группами (семейными парами) одного поколения. */
export const UNIT_GAP = 28;

/** Карточка сцены: позиция центра, размеры и цвет поколения. */
export interface LayoutCard {
  personId: string;
  display: string;
  sex: TreeGraphNode['sex'];
  birth: string | null;
  death: string | null;
  /** Поколение: 0 — центральная персона, < 0 — предки, > 0 — потомки. */
  generation: number;
  /** Порядковый номер строки внутри поколения. */
  row: number;
  /** Центр карточки по горизонтали. */
  x: number;
  /** Центр карточки по вертикали. */
  y: number;
  width: number;
  height: number;
  /** Цвет заливки карточки (0xRRGGBB). */
  color: number;
  isCenter: boolean;
  /** Узел не связан с центром и вынесен отдельной полосой под деревом. */
  detached: boolean;
}

/** Ребро, у которого оба конца попали в отрисованный срез. */
export interface LayoutEdge {
  kind: GraphEdgeKind;
  from: string;
  to: string;
}

/** Границы сцены в мировых координатах; нужны для кнопки «домой» и fit. */
export interface LayoutBounds {
  minX: number;
  minY: number;
  maxX: number;
  maxY: number;
  width: number;
  height: number;
}

/** Результат раскладки. */
export interface TreeLayout {
  /** Фактический центр: запрошенный или первый узел графа. */
  centerPersonId: string;
  nodes: LayoutCard[];
  edges: LayoutEdge[];
  bounds: LayoutBounds;
  /** Сколько уникальных персон пришло в графе. */
  total: number;
  /** Сколько карточек реально отрисовано (не больше maxNodes). */
  shown: number;
  /** Сервер обрезал срез или клиент упёрся в лимит отрисовки. */
  truncated: boolean;
  maxNodes: number;
  ancestorGenerations: number;
  descendantGenerations: number;
}

/** Настройки раскладки. */
export interface LayoutOptions {
  /** Идентификатор центральной персоны; иначе берётся первый узел. */
  centerPersonId?: string;
  /** Лимит отрисовки; по умолчанию и максимум — {@link MAX_RENDER_NODES}. */
  maxNodes?: number;
}

interface NormalizedEdge {
  kind: GraphEdgeKind;
  from: string;
  to: string;
}

interface Adjacency {
  children: Map<string, string[]>;
  parents: Map<string, string[]>;
  partners: Map<string, string[]>;
  /** Все соседи для обхода: родители, дети и партнёры. */
  undirected: Map<string, string[]>;
  partnerEdges: Array<{ from: string; to: string }>;
}

interface Unit {
  /** Идентификатор корня группы; стабилен между запусками. */
  id: string;
  generation: number;
  detached: boolean;
  members: string[];
  height: number;
  top: number;
  order: number;
}

const CENTER_COLOR = 0x2f5d50;
const DESCENDANT_COLORS = [0xdcebe3, 0xcfe1d8, 0xc0d6cb, 0xb2c9bd, 0xa4bcb0];
const ANCESTOR_COLORS = [0xe9dfc9, 0xdfd2b8, 0xd5c7a7, 0xcbbd9c, 0xc1b391];

/** Цвет карточки по поколению: центр тёмный, предки тёплые, потомки холодные. */
export function generationColor(generation: number): number {
  if (generation === 0) {
    return CENTER_COLOR;
  }
  const palette = generation > 0 ? DESCENDANT_COLORS : ANCESTOR_COLORS;
  const index = Math.min(Math.abs(generation) - 1, palette.length - 1);
  return palette[index];
}

/** Цвет текста, контрастный заливке поколения. */
export function generationTextColor(generation: number): number {
  return generation === 0 ? 0xffffff : 0x24281f;
}

function compareIds(left: string, right: string): number {
  if (left < right) {
    return -1;
  }
  return left > right ? 1 : 0;
}

function normalizeMaxNodes(value: number | undefined): number {
  if (value === undefined || !Number.isFinite(value)) {
    return MAX_RENDER_NODES;
  }
  return Math.max(1, Math.min(MAX_RENDER_NODES, Math.floor(value)));
}

function addNeighbour(map: Map<string, string[]>, from: string, to: string): void {
  const list = map.get(from);
  if (list === undefined) {
    map.set(from, [to]);
  } else {
    list.push(to);
  }
}

function dedupeAdjacency(map: Map<string, string[]>): void {
  for (const [key, values] of map) {
    map.set(key, [...new Set(values)].sort(compareIds));
  }
}

function normalizeGraph(graph: TreeGraph, limit: number): {
  nodes: Map<string, TreeGraphNode>;
  edges: NormalizedEdge[];
  adjacency: Adjacency;
  total: number;
  truncated: boolean;
  selected: Set<string>;
} {
  const nodes = new Map<string, TreeGraphNode>();
  for (const node of graph.nodes) {
    if (typeof node.personId !== 'string' || node.personId === '' || nodes.has(node.personId)) {
      continue;
    }
    nodes.set(node.personId, node);
  }
  const total = nodes.size;

  const edges: NormalizedEdge[] = [];
  const seenEdges = new Set<string>();
  for (const edge of graph.edges) {
    if (
      (edge.kind !== 'parent-child' && edge.kind !== 'partner') ||
      typeof edge.from !== 'string' ||
      typeof edge.to !== 'string' ||
      edge.from === edge.to ||
      !nodes.has(edge.from) ||
      !nodes.has(edge.to)
    ) {
      continue;
    }
    const key =
      edge.kind === 'partner' && edge.from > edge.to
        ? `partner:${edge.to}|${edge.from}`
        : `${edge.kind}:${edge.from}|${edge.to}`;
    if (seenEdges.has(key)) {
      continue;
    }
    seenEdges.add(key);
    edges.push({ kind: edge.kind, from: edge.from, to: edge.to });
  }

  const children = new Map<string, string[]>();
  const parents = new Map<string, string[]>();
  const partners = new Map<string, string[]>();
  const undirected = new Map<string, string[]>();
  const partnerEdges: Array<{ from: string; to: string }> = [];
  for (const edge of edges) {
    if (edge.kind === 'parent-child') {
      addNeighbour(children, edge.from, edge.to);
      addNeighbour(parents, edge.to, edge.from);
      addNeighbour(undirected, edge.from, edge.to);
      addNeighbour(undirected, edge.to, edge.from);
    } else {
      addNeighbour(partners, edge.from, edge.to);
      addNeighbour(partners, edge.to, edge.from);
      addNeighbour(undirected, edge.from, edge.to);
      addNeighbour(undirected, edge.to, edge.from);
      partnerEdges.push({ from: edge.from, to: edge.to });
    }
  }
  for (const map of [children, parents, partners, undirected]) {
    dedupeAdjacency(map);
  }

  return {
    nodes,
    edges,
    adjacency: { children, parents, partners, undirected, partnerEdges },
    total,
    truncated: graph.truncated || total > limit,
    selected: new Set<string>(),
  };
}

function pickCenter(nodes: Map<string, TreeGraphNode>, requested: string | undefined): string {
  if (requested !== undefined && nodes.has(requested)) {
    return requested;
  }
  const first = nodes.keys().next();
  return first.done ? '' : first.value;
}

/**
 * Выбрать до `limit` узлов, начиная от центра: сначала компонента центра в
 * порядке BFS, затем изоляты и отрезанные компоненты по алфавиту.
 */
function selectNodes(
  nodes: Map<string, TreeGraphNode>,
  adjacency: Adjacency,
  center: string,
  limit: number,
): Set<string> {
  const selected = new Set<string>();
  if (nodes.size === 0 || center === '') {
    return selected;
  }
  selected.add(center);
  const queue: string[] = [center];
  let head = 0;
  while (head < queue.length && selected.size < limit) {
    const id = queue[head];
    head += 1;
    for (const neighbour of adjacency.undirected.get(id) ?? []) {
      if (selected.size >= limit) {
        break;
      }
      if (!selected.has(neighbour)) {
        selected.add(neighbour);
        queue.push(neighbour);
      }
    }
  }
  if (selected.size < limit) {
    for (const id of [...nodes.keys()].sort(compareIds)) {
      if (selected.size >= limit) {
        break;
      }
      selected.add(id);
    }
  }
  return selected;
}

interface GenerationInfo {
  generation: Map<string, number>;
  detached: Set<string>;
}

interface NeighbourStep {
  id: string;
  delta: number;
  priority: number;
}

function neighbourSteps(id: string, adjacency: Adjacency): NeighbourStep[] {
  const steps: NeighbourStep[] = [];
  for (const partner of adjacency.partners.get(id) ?? []) {
    steps.push({ id: partner, delta: 0, priority: 0 });
  }
  for (const parent of adjacency.parents.get(id) ?? []) {
    steps.push({ id: parent, delta: -1, priority: 1 });
  }
  for (const child of adjacency.children.get(id) ?? []) {
    steps.push({ id: child, delta: 1, priority: 2 });
  }
  steps.sort(
    (left, right) => left.priority - right.priority || compareIds(left.id, right.id),
  );
  return steps;
}

/**
 * Присвоить каждому узлу поколение обходом в ширину от центра.
 *
 * Партнёр наследует поколение (приоритет выше, чем у родителя/ребёнка),
 * поэтому супруги не разъезжаются по разным колонкам. Обход помечает
 * посещённые узлы, так что цикл `A → B → A` не зацикливает раскладку.
 * Компоненты, недостижимые от центра, получают собственные поколения и
 * признак `detached`.
 */
function assignGenerations(
  nodeIds: string[],
  adjacency: Adjacency,
  center: string,
): GenerationInfo {
  const generation = new Map<string, number>();
  const detached = new Set<string>();
  if (nodeIds.length === 0) {
    return { generation, detached };
  }

  const walk = (start: string, markDetached: boolean): void => {
    generation.set(start, 0);
    if (markDetached) {
      detached.add(start);
    }
    const queue: string[] = [start];
    let head = 0;
    while (head < queue.length) {
      const id = queue[head];
      head += 1;
      const base = generation.get(id) ?? 0;
      for (const step of neighbourSteps(id, adjacency)) {
        if (generation.has(step.id)) {
          continue;
        }
        generation.set(step.id, base + step.delta);
        if (markDetached) {
          detached.add(step.id);
        }
        queue.push(step.id);
      }
    }
  };

  walk(center, false);
  for (const id of nodeIds) {
    if (!generation.has(id)) {
      walk(id, true);
    }
  }
  return { generation, detached };
}

function memberRank(
  left: string,
  right: string,
  nodes: Map<string, TreeGraphNode>,
  center: string,
): number {
  if (left === center || right === center) {
    return left === center ? -1 : 1;
  }
  const sexRank = { male: 0, female: 1, unknown: 2 } as const;
  const leftSex = nodes.get(left)?.sex ?? 'unknown';
  const rightSex = nodes.get(right)?.sex ?? 'unknown';
  return sexRank[leftSex] - sexRank[rightSex] || compareIds(left, right);
}

/** Склеить супругов в группы (unit): внутри группы карточки идут подряд. */
function buildUnits(
  nodeIds: string[],
  generation: GenerationInfo,
  adjacency: Adjacency,
  nodes: Map<string, TreeGraphNode>,
  center: string,
): Unit[] {
  const parent = new Map<string, string>();
  for (const id of nodeIds) {
    parent.set(id, id);
  }
  const find = (id: string): string => {
    let root = id;
    while (parent.get(root) !== root) {
      root = parent.get(root) ?? root;
    }
    let current = id;
    while (parent.get(current) !== root) {
      const next = parent.get(current) ?? root;
      parent.set(current, root);
      current = next;
    }
    return root;
  };
  const union = (left: string, right: string): void => {
    const leftRoot = find(left);
    const rightRoot = find(right);
    if (leftRoot !== rightRoot) {
      parent.set(rightRoot, leftRoot);
    }
  };

  for (const edge of adjacency.partnerEdges) {
    if (
      parent.has(edge.from) &&
      parent.has(edge.to) &&
      generation.generation.get(edge.from) === generation.generation.get(edge.to) &&
      generation.detached.has(edge.from) === generation.detached.has(edge.to)
    ) {
      union(edge.from, edge.to);
    }
  }

  const groups = new Map<string, string[]>();
  for (const id of nodeIds) {
    const root = find(id);
    const members = groups.get(root);
    if (members === undefined) {
      groups.set(root, [id]);
    } else {
      members.push(id);
    }
  }

  const units: Unit[] = [];
  for (const [id, members] of groups) {
    members.sort((left, right) => memberRank(left, right, nodes, center));
    units.push({
      id,
      generation: generation.generation.get(members[0]) ?? 0,
      detached: generation.detached.has(members[0]),
      members,
      height: members.length * CARD_HEIGHT + (members.length - 1) * ROW_GAP,
      top: 0,
      order: 0,
    });
  }
  return units;
}

function anchorScore(
  unit: Unit,
  neighbourGeneration: number,
  useParents: boolean,
  adjacency: Adjacency,
  unitByNode: Map<string, Unit>,
): number {
  let sum = 0;
  let count = 0;
  for (const member of unit.members) {
    const neighbours = useParents
      ? (adjacency.parents.get(member) ?? [])
      : (adjacency.children.get(member) ?? []);
    for (const neighbour of neighbours) {
      const anchor = unitByNode.get(neighbour);
      if (
        anchor === undefined ||
        anchor.detached ||
        anchor.generation !== neighbourGeneration
      ) {
        continue;
      }
      sum += anchor.order;
      count += 1;
    }
  }
  return count === 0 ? Number.POSITIVE_INFINITY : sum / count;
}

function compareScores(left: number, right: number): number {
  if (left === right) {
    return 0;
  }
  if (!Number.isFinite(left)) {
    return 1;
  }
  if (!Number.isFinite(right)) {
    return -1;
  }
  return left - right;
}

interface Bands {
  normal: Map<number, Unit[]>;
  detached: Unit[];
}

/**
 * Упорядочить группы по вертикали. Поколение 0 начинается с группы центра;
 * дальше поколения раскладываются наружу, а порядок группы — барицентр
 * соседей в уже разложенном соседнем поколении (родителей для потомков,
 * детей для предков). Это уменьшает пересечения линий без полного Sugiyama.
 */
function orderUnits(units: Unit[], center: string, adjacency: Adjacency): Bands {
  const normal = new Map<number, Unit[]>();
  const detached: Unit[] = [];
  const unitByNode = new Map<string, Unit>();
  for (const unit of units) {
    for (const member of unit.members) {
      unitByNode.set(member, unit);
    }
    if (unit.detached) {
      detached.push(unit);
    } else {
      const list = normal.get(unit.generation);
      if (list === undefined) {
        normal.set(unit.generation, [unit]);
      } else {
        list.push(unit);
      }
    }
  }

  detached.sort((left, right) => compareIds(left.id, right.id));

  const centerUnits = normal.get(0) ?? [];
  centerUnits.sort((left, right) => {
    const leftCenter = left.members.includes(center) ? 0 : 1;
    const rightCenter = right.members.includes(center) ? 0 : 1;
    return leftCenter - rightCenter || compareIds(left.id, right.id);
  });
  centerUnits.forEach((unit, index) => {
    unit.order = index;
  });
  normal.set(0, centerUnits);

  const generations = [...normal.keys()].filter((generation) => generation !== 0);
  for (const generation of generations.filter((value) => value > 0).sort((a, b) => a - b)) {
    const list = normal.get(generation) ?? [];
    const scored = list.map((unit) => ({
      unit,
      score: anchorScore(unit, generation - 1, true, adjacency, unitByNode),
    }));
    scored.sort(
      (left, right) =>
        compareScores(left.score, right.score) || compareIds(left.unit.id, right.unit.id),
    );
    scored.forEach((item, index) => {
      item.unit.order = index;
    });
    normal.set(
      generation,
      scored.map((item) => item.unit),
    );
  }
  for (const generation of generations.filter((value) => value < 0).sort((a, b) => b - a)) {
    const list = normal.get(generation) ?? [];
    const scored = list.map((unit) => ({
      unit,
      score: anchorScore(unit, generation + 1, false, adjacency, unitByNode),
    }));
    scored.sort(
      (left, right) =>
        compareScores(left.score, right.score) || compareIds(left.unit.id, right.unit.id),
    );
    scored.forEach((item, index) => {
      item.unit.order = index;
    });
    normal.set(
      generation,
      scored.map((item) => item.unit),
    );
  }

  return { normal, detached };
}

function computeBounds(cards: LayoutCard[]): LayoutBounds {
  if (cards.length === 0) {
    return { minX: 0, minY: 0, maxX: 0, maxY: 0, width: 0, height: 0 };
  }
  let minX = Number.POSITIVE_INFINITY;
  let minY = Number.POSITIVE_INFINITY;
  let maxX = Number.NEGATIVE_INFINITY;
  let maxY = Number.NEGATIVE_INFINITY;
  for (const card of cards) {
    minX = Math.min(minX, card.x - card.width / 2);
    minY = Math.min(minY, card.y - card.height / 2);
    maxX = Math.max(maxX, card.x + card.width / 2);
    maxY = Math.max(maxY, card.y + card.height / 2);
  }
  return {
    minX,
    minY,
    maxX,
    maxY,
    width: maxX - minX,
    height: maxY - minY,
  };
}

/**
 * Разложить срез графа.
 *
 * Контракт результата:
 * - центральная карточка имеет координаты (0, 0);
 * - `x = generation * (CARD_WIDTH + COLUMN_GAP)`, поэтому предки левее,
 *   потомки правее;
 * - карточки супругов в одной группе стоят подряд с зазором `ROW_GAP`;
 * - изоляты и отрезанные компоненты лежат отдельной полосой под деревом;
 * - при числе узлов больше `maxNodes` (500) раскладка содержит только
 *   первые `maxNodes` и `truncated: true`.
 */
export function layoutGraph(graph: TreeGraph, options: LayoutOptions = {}): TreeLayout {
  const maxNodes = normalizeMaxNodes(options.maxNodes);
  const normalized = normalizeGraph(graph, maxNodes);
  const { nodes, adjacency, total } = normalized;
  const center = pickCenter(nodes, options.centerPersonId);
  const selected = selectNodes(nodes, adjacency, center, maxNodes);
  const shownIds = [...selected];
  const generation = assignGenerations(shownIds, adjacency, center);
  const units = buildUnits(shownIds, generation, adjacency, nodes, center);
  const bands = orderUnits(units, center, adjacency);

  const cards: LayoutCard[] = [];
  const cardsById = new Map<string, LayoutCard>();
  const columnWidth = CARD_WIDTH + COLUMN_GAP;

  const placeUnit = (
    unit: Unit,
    generationNumber: number,
    x: number,
    top: number,
    detached: boolean,
    rowStart: number,
  ): void => {
    unit.top = top;
    unit.members.forEach((personId, index) => {
      const node = nodes.get(personId);
      if (node === undefined) {
        return;
      }
      const card: LayoutCard = {
        personId,
        display: node.display,
        sex: node.sex,
        birth: node.birth,
        death: node.death,
        generation: generationNumber,
        row: rowStart + index,
        x,
        y: top + index * (CARD_HEIGHT + ROW_GAP) + CARD_HEIGHT / 2,
        width: CARD_WIDTH,
        height: CARD_HEIGHT,
        color: generationColor(generationNumber),
        isCenter: personId === center,
        detached,
      };
      cards.push(card);
      cardsById.set(personId, card);
    });
  };

  const generations = [...bands.normal.keys()].sort((left, right) => left - right);
  for (const generationNumber of generations) {
    const list = bands.normal.get(generationNumber) ?? [];
    const totalHeight =
      list.reduce((sum, unit) => sum + unit.height, 0) +
      Math.max(0, list.length - 1) * UNIT_GAP;
    // Поколение центра начинается с карточки центра в y = 0 и растёт вниз;
    // остальные поколения центрируются вокруг горизонтальной оси.
    let top = generationNumber === 0 ? -CARD_HEIGHT / 2 : -totalHeight / 2;
    let rowStart = 0;
    for (const unit of list) {
      placeUnit(unit, generationNumber, generationNumber * columnWidth, top, false, rowStart);
      top += unit.height + UNIT_GAP;
      rowStart += unit.members.length;
    }
  }

  const mainMaxY = cards.reduce(
    (max, card) => Math.max(max, card.y + card.height / 2),
    Number.NEGATIVE_INFINITY,
  );
  let detachedTop =
    cards.length === 0 || !Number.isFinite(mainMaxY) ? 0 : mainMaxY + UNIT_GAP;
  let detachedRow = 0;
  for (const unit of bands.detached) {
    placeUnit(unit, unit.generation, 0, detachedTop, true, detachedRow);
    detachedTop += unit.height + UNIT_GAP;
    detachedRow += unit.members.length;
  }

  cards.sort((left, right) => {
    if (left.isCenter !== right.isCenter) {
      return left.isCenter ? -1 : 1;
    }
    if (left.detached !== right.detached) {
      return left.detached ? 1 : -1;
    }
    return (
      left.generation - right.generation ||
      left.row - right.row ||
      compareIds(left.personId, right.personId)
    );
  });

  const edges: LayoutEdge[] = normalized.edges
    .filter((edge) => cardsById.has(edge.from) && cardsById.has(edge.to))
    .map((edge) => ({ kind: edge.kind, from: edge.from, to: edge.to }));

  let minGeneration = 0;
  let maxGeneration = 0;
  for (const card of cards) {
    if (card.detached) {
      continue;
    }
    minGeneration = Math.min(minGeneration, card.generation);
    maxGeneration = Math.max(maxGeneration, card.generation);
  }

  return {
    centerPersonId: center,
    nodes: cards,
    edges,
    bounds: computeBounds(cards),
    total,
    shown: cards.length,
    truncated: normalized.truncated,
    maxNodes,
    ancestorGenerations: Math.max(0, -minGeneration),
    descendantGenerations: Math.max(0, maxGeneration),
  };
}
