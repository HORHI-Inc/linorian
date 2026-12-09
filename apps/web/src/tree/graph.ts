import { apiFetch } from '../api/client';

/** Пол персоны в срезе графа (контракт 0.5.0). */
export type GraphSex = 'male' | 'female' | 'unknown';

/** Вид ребра среза: родитель–ребёнок или партнёры. */
export type GraphEdgeKind = 'parent-child' | 'partner';

/**
 * Узел среза `GET /trees/{treeId}/graph`: персона с кратким именем и
 * границами дат рождения и смерти (`YYYY-MM-DD` или null).
 */
export interface TreeGraphNode {
  personId: string;
  /** «Имя Фамилия» из ответа; пустая строка, если имени нет. */
  display: string;
  sex: GraphSex;
  birth: string | null;
  death: string | null;
}

/** Ребро среза. Для `partner` направление не смысловое. */
export interface TreeGraphEdge {
  kind: GraphEdgeKind;
  from: string;
  to: string;
}

/** Ответ графа: узлы, рёбра и признак обрезки сервером. */
export interface TreeGraph {
  nodes: TreeGraphNode[];
  edges: TreeGraphEdge[];
  truncated: boolean;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function pickString(source: Record<string, unknown>, ...keys: string[]): string | undefined {
  for (const key of keys) {
    const value = source[key];
    if (typeof value === 'string' && value.trim() !== '') {
      return value;
    }
  }
  return undefined;
}

function pickNullableString(
  source: Record<string, unknown>,
  ...keys: string[]
): string | null {
  for (const key of keys) {
    const value = source[key];
    if (typeof value === 'string' && value.trim() !== '') {
      return value;
    }
  }
  return null;
}

function parseSex(value: unknown): GraphSex {
  if (value === 'male' || value === 'female' || value === 'unknown') {
    return value;
  }
  return 'unknown';
}

/**
 * Разобрать ответ графа, терпимо к имени поля идентификатора и к лишним
 * полям. Контракт 0.5.0 фиксирует `personId`, но клиент не падает, если
 * сервер отдал `id`: страница дерева должна пережить расхождение.
 */
export function parseTreeGraph(payload: unknown): TreeGraph {
  if (!isRecord(payload)) {
    return { nodes: [], edges: [], truncated: false };
  }

  const nodes: TreeGraphNode[] = [];
  const seenNodes = new Set<string>();
  const rawNodes = Array.isArray(payload.nodes) ? payload.nodes : [];
  for (const rawNode of rawNodes) {
    if (!isRecord(rawNode)) {
      continue;
    }
    const personId = pickString(rawNode, 'personId', 'person_id', 'id');
    if (personId === undefined || seenNodes.has(personId)) {
      continue;
    }
    seenNodes.add(personId);
    nodes.push({
      personId,
      display: pickString(rawNode, 'display', 'name', 'displayName') ?? '',
      sex: parseSex(rawNode.sex),
      birth: pickNullableString(rawNode, 'birth', 'birthDate'),
      death: pickNullableString(rawNode, 'death', 'deathDate'),
    });
  }

  const edges: TreeGraphEdge[] = [];
  const seenEdges = new Set<string>();
  const rawEdges = Array.isArray(payload.edges) ? payload.edges : [];
  for (const rawEdge of rawEdges) {
    if (!isRecord(rawEdge)) {
      continue;
    }
    const kind = rawEdge.kind;
    const from = pickString(rawEdge, 'from', 'source');
    const to = pickString(rawEdge, 'to', 'target');
    if (
      (kind !== 'parent-child' && kind !== 'partner') ||
      from === undefined ||
      to === undefined ||
      from === to ||
      !seenNodes.has(from) ||
      !seenNodes.has(to)
    ) {
      continue;
    }
    const key =
      kind === 'partner' && from > to ? `partner:${to}|${from}` : `${kind}:${from}|${to}`;
    if (seenEdges.has(key)) {
      continue;
    }
    seenEdges.add(key);
    edges.push({ kind, from, to });
  }

  return {
    nodes,
    edges,
    truncated: payload.truncated === true,
  };
}

/**
 * Загрузить срез графа вокруг центральной персоны.
 *
 * Глубина в каждую сторону — 0…5, сервер подрезает большее значение и не
 * отдаёт больше 500 узлов (`truncated: true`). `signal` позволяет отменить
 * устаревший запрос при смене глубины.
 */
export async function fetchTreeGraph(
  treeId: string,
  centerPersonId: string,
  ancestorDepth: number,
  descendantDepth: number,
  signal?: AbortSignal,
): Promise<TreeGraph> {
  const params = new URLSearchParams({
    centerPersonId,
    ancestorDepth: String(ancestorDepth),
    descendantDepth: String(descendantDepth),
  });
  const payload = await apiFetch<unknown>(
    `/trees/${encodeURIComponent(treeId)}/graph?${params.toString()}`,
    signal === undefined ? {} : { signal },
  );
  return parseTreeGraph(payload);
}

function dateYear(value: string | null): string {
  if (value === null) {
    return '';
  }
  const match = value.match(/\d{4}/);
  return match?.[0] ?? '';
}

/** Годы для карточки: «1900 — 1970», «р. 1900», «ум. 1970» или пусто. */
export function formatNodeYears(node: TreeGraphNode): string {
  const birth = dateYear(node.birth);
  const death = dateYear(node.death);
  if (birth !== '' && death !== '') {
    return birth === death ? birth : `${birth} — ${death}`;
  }
  if (birth !== '') {
    return `р. ${birth}`;
  }
  if (death !== '') {
    return `ум. ${death}`;
  }
  return '';
}
