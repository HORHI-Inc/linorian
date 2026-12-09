import { Container, Application, Graphics, Rectangle, Text } from 'pixi.js';
import type { FederatedPointerEvent } from 'pixi.js';
import { useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { formatNodeYears } from './graph';
import type { LayoutCard, TreeLayout } from './layout';
import { CARD_HEIGHT, CARD_WIDTH, generationTextColor } from './layout';

/**
 * Интерактивная сцена дерева на PixiJS.
 *
 * Компонент лениво грузится страницей и создаётся только при доступном
 * WebGL. В jsdom и в браузере без WebGL сцена не создаётся — страница
 * показывает fallback-список персон. Сцена рисует карточки и рёбра в
 * мировом контейнере: pan — перетаскивание мышью, zoom — колесо, клик по
 * карточке — переход в карточку персоны, «Домой» возвращает к центру.
 */

const MIN_SCALE = 0.2;
const MAX_SCALE = 2.5;
const DRAG_THRESHOLD = 4;

export interface TreeCanvasProps {
  layout: TreeLayout;
  /** Вызывается, если PixiJS/WebGL не удалось запустить: страница покажет fallback. */
  onUnavailable?: () => void;
}

const overlayButtonStyle = {
  appearance: 'none',
  border: '1px solid var(--line-strong)',
  borderRadius: '999px',
  background: 'var(--surface, #fffdf8)',
  color: 'var(--ink, #24281f)',
  padding: '0.35rem 0.8rem',
  font: 'inherit',
  fontSize: '0.85rem',
  fontWeight: 600,
  cursor: 'pointer',
} as const;

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

function cardLineColor(kind: 'parent-child' | 'partner'): number {
  return kind === 'partner' ? 0x2f5d50 : 0x9a927f;
}

export function TreeCanvas({ layout, onUnavailable }: TreeCanvasProps) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const homeRef = useRef<() => void>(() => {});
  const navigate = useNavigate();
  const [app, setApp] = useState<Application | null>(null);
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [scale, setScale] = useState(1);
  const onUnavailableRef = useRef(onUnavailable);
  onUnavailableRef.current = onUnavailable;

  useEffect(() => {
    const host = hostRef.current;
    if (host === null) {
      return;
    }

    let cancelled = false;
    const application = new Application();

    const start = async (): Promise<void> => {
      try {
        await application.init({
          background: '#f5f2eb',
          antialias: true,
          autoDensity: true,
          resolution: Math.min(window.devicePixelRatio || 1, 2),
          resizeTo: host,
          preference: 'webgl',
        });
      } catch {
        if (!cancelled) {
          setStatus('error');
          onUnavailableRef.current?.();
        }
        return;
      }
      if (cancelled) {
        return;
      }
      host.appendChild(application.canvas);
      application.stage.eventMode = 'static';
      application.stage.hitArea = application.screen;
      application.stage.cursor = 'grab';
      setApp(application);
      setStatus('ready');
    };
    void start();

    return () => {
      cancelled = true;
      setApp(null);
      setStatus('loading');
      homeRef.current = () => {};
      try {
        application.destroy(true, { children: true });
      } catch {
        // Инициализация могла не завершиться — уничтожать нечего.
      }
    };
  }, []);

  useEffect(() => {
    if (app === null) {
      return;
    }

    const world = new Container();
    const edgeLayer = new Container();
    const cardLayer = new Container();
    world.addChild(edgeLayer, cardLayer);
    const stage = app.stage;
    const canvas = app.canvas;
    stage.addChild(world);

    const cardById = new Map<string, LayoutCard>();
    for (const card of layout.nodes) {
      cardById.set(card.personId, card);
    }

    for (const edge of layout.edges) {
      const from = cardById.get(edge.from);
      const to = cardById.get(edge.to);
      if (from === undefined || to === undefined) {
        continue;
      }
      const line = new Graphics();
      line.label = `${edge.kind}:${edge.from}->${edge.to}`;
      if (edge.kind === 'partner') {
        // Скобка справа от пары: линия не путается с родитель–ребёнок.
        const bracketX = Math.max(from.x, to.x) + CARD_WIDTH / 2 + 12;
        line
          .moveTo(from.x + CARD_WIDTH / 2, from.y)
          .lineTo(bracketX, from.y)
          .lineTo(bracketX, to.y)
          .lineTo(to.x + CARD_WIDTH / 2, to.y)
          .stroke({ color: cardLineColor('partner'), width: 2, alpha: 0.45 });
      } else if (Math.abs(from.x - to.x) < 1) {
        // Цикл или вырожденное ребро: соединяем нижнюю карточку с верхней.
        const upper = from.y <= to.y ? from : to;
        const lower = from.y <= to.y ? to : from;
        line
          .moveTo(upper.x, upper.y + CARD_HEIGHT / 2)
          .lineTo(lower.x, lower.y - CARD_HEIGHT / 2)
          .stroke({ color: cardLineColor('parent-child'), width: 1.5, alpha: 0.8 });
      } else {
        const midX = (from.x + to.x) / 2;
        const fromX = from.x < to.x ? from.x + CARD_WIDTH / 2 : from.x - CARD_WIDTH / 2;
        const toX = from.x < to.x ? to.x - CARD_WIDTH / 2 : to.x + CARD_WIDTH / 2;
        line
          .moveTo(fromX, from.y)
          .lineTo(midX, from.y)
          .lineTo(midX, to.y)
          .lineTo(toX, to.y)
          .stroke({ color: cardLineColor('parent-child'), width: 1.5, alpha: 0.8 });
      }
      edgeLayer.addChild(line);
    }

    const movedRef = { current: false };
    const dragRef = {
      current: null as null | {
        clientX: number;
        clientY: number;
        worldX: number;
        worldY: number;
      },
    };

    // Виртуализация видимой области: карточки за пределами экрана (с
    // запасом) не попадают в отрисовку. Для среза в 500 карточек это
    // недорого, но снимает лишнюю работу при масштабировании.
    const renderedCards: Array<{ card: LayoutCard; view: Container }> = [];
    const updateVisibility = (): void => {
      const currentScale = world.scale.x;
      const margin = 240;
      const left = (-margin - world.x) / currentScale;
      const right = (app.screen.width + margin - world.x) / currentScale;
      const top = (-margin - world.y) / currentScale;
      const bottom = (app.screen.height + margin - world.y) / currentScale;
      for (const entry of renderedCards) {
        const { card, view } = entry;
        view.visible =
          card.x + card.width / 2 >= left &&
          card.x - card.width / 2 <= right &&
          card.y + card.height / 2 >= top &&
          card.y - card.height / 2 <= bottom;
      }
    };

    const openPerson = (personId: string): void => {
      navigate(`/persons/${encodeURIComponent(personId)}`);
    };

    for (const card of layout.nodes) {
      const cardContainer = new Container();
      cardContainer.position.set(card.x, card.y);
      cardContainer.eventMode = 'static';
      cardContainer.cursor = 'pointer';
      cardContainer.hitArea = new Rectangle(
        -card.width / 2,
        -card.height / 2,
        card.width,
        card.height,
      );
      cardContainer.label = `person:${card.personId}`;

      const background = new Graphics()
        .roundRect(-card.width / 2, -card.height / 2, card.width, card.height, 10)
        .fill({ color: card.color })
        .stroke({
          color: card.isCenter ? 0xffffff : 0xcec6b4,
          width: card.isCenter ? 2 : 1,
          alpha: card.isCenter ? 0.9 : 0.8,
        });
      cardContainer.addChild(background);

      const years = formatNodeYears(card);
      const textColor = generationTextColor(card.generation);
      const name = new Text({
        text: card.display.trim() === '' ? 'Имя неизвестно' : card.display,
        style: {
          fontFamily: 'Segoe UI, Arial, sans-serif',
          fontSize: 13,
          fontWeight: '600',
          fill: textColor,
          align: 'center',
          wordWrap: true,
          wordWrapWidth: card.width - 20,
          lineHeight: 16,
        },
      });
      name.anchor.set(0.5);
      name.position.set(0, years === '' ? 0 : -9);
      cardContainer.addChild(name);

      if (years !== '') {
        const dates = new Text({
          text: years,
          style: {
            fontFamily: 'Segoe UI, Arial, sans-serif',
            fontSize: 11,
            fill: textColor,
            align: 'center',
          },
        });
        dates.anchor.set(0.5);
        dates.position.set(0, 19);
        dates.alpha = 0.85;
        cardContainer.addChild(dates);
      }

      cardContainer.on('pointertap', () => {
        if (movedRef.current) {
          movedRef.current = false;
          return;
        }
        openPerson(card.personId);
      });
      cardLayer.addChild(cardContainer);
      renderedCards.push({ card, view: cardContainer });
    }

    const home = (): void => {
      const center = layout.nodes.find((card) => card.isCenter) ?? layout.nodes[0];
      const targetScale = 1;
      world.scale.set(targetScale);
      world.x = app.screen.width / 2 - (center?.x ?? 0) * targetScale;
      world.y = app.screen.height / 2 - (center?.y ?? 0) * targetScale;
      setScale(targetScale);
      updateVisibility();
    };
    homeRef.current = home;
    home();

    const onPointerDown = (event: FederatedPointerEvent): void => {
      if (event.button !== 0) {
        return;
      }
      dragRef.current = {
        clientX: event.clientX,
        clientY: event.clientY,
        worldX: world.x,
        worldY: world.y,
      };
      movedRef.current = false;
      stage.cursor = 'grabbing';
    };
    const onWindowPointerMove = (event: PointerEvent): void => {
      const drag = dragRef.current;
      if (drag === null) {
        return;
      }
      const dx = event.clientX - drag.clientX;
      const dy = event.clientY - drag.clientY;
      if (Math.hypot(dx, dy) > DRAG_THRESHOLD) {
        movedRef.current = true;
      }
      world.x = drag.worldX + dx;
      world.y = drag.worldY + dy;
      updateVisibility();
      event.preventDefault();
    };
    const onWindowPointerUp = (): void => {
      if (dragRef.current === null) {
        return;
      }
      dragRef.current = null;
      stage.cursor = 'grab';
    };

    const onWheel = (event: WheelEvent): void => {
      event.preventDefault();
      const rect = canvas.getBoundingClientRect();      const pointerX = event.clientX - rect.left;
      const pointerY = event.clientY - rect.top;
      const currentScale = world.scale.x;
      const factor = event.deltaY < 0 ? 1.12 : 1 / 1.12;
      const nextScale = clamp(currentScale * factor, MIN_SCALE, MAX_SCALE);
      if (nextScale === currentScale) {
        return;
      }
      const worldX = (pointerX - world.x) / currentScale;
      const worldY = (pointerY - world.y) / currentScale;
      world.scale.set(nextScale);
      world.x = pointerX - worldX * nextScale;
      world.y = pointerY - worldY * nextScale;
      setScale(nextScale);
      updateVisibility();
    };

    // Вписываем сцену в экран: без этого срез может оказаться за пределами
    // видимой области, и дерево выглядит пустым. «Домой» повторяет вписывание.
    const bounds = layout.nodes.reduce(
      (acc, card) => ({
        minX: Math.min(acc.minX, card.x - card.width / 2),
        maxX: Math.max(acc.maxX, card.x + card.width / 2),
        minY: Math.min(acc.minY, card.y - card.height / 2),
        maxY: Math.max(acc.maxY, card.y + card.height / 2),
      }),
      { minX: Infinity, maxX: -Infinity, minY: Infinity, maxY: -Infinity },
    );

    const fitToView = (): void => {
      if (!Number.isFinite(bounds.minX) || !Number.isFinite(bounds.minY)) {
        return;
      }
      const padding = 56;
      const width = Math.max(bounds.maxX - bounds.minX, 1);
      const height = Math.max(bounds.maxY - bounds.minY, 1);
      const nextScale = clamp(
        Math.min(
          (app.screen.width - padding * 2) / width,
          (app.screen.height - padding * 2) / height,
          1.2,
        ),
        MIN_SCALE,
        MAX_SCALE,
      );
      world.scale.set(nextScale);
      world.x = app.screen.width / 2 - ((bounds.minX + bounds.maxX) / 2) * nextScale;
      world.y = app.screen.height / 2 - ((bounds.minY + bounds.maxY) / 2) * nextScale;
      setScale(nextScale);
      updateVisibility();
    };
    homeRef.current = fitToView;
    fitToView();

    stage.on('pointerdown', onPointerDown);
    window.addEventListener('pointermove', onWindowPointerMove);
    window.addEventListener('pointerup', onWindowPointerUp);
    window.addEventListener('pointercancel', onWindowPointerUp);
    window.addEventListener('resize', fitToView);
    canvas.addEventListener('wheel', onWheel, { passive: false });

    return () => {
      window.removeEventListener('pointermove', onWindowPointerMove);
      window.removeEventListener('pointerup', onWindowPointerUp);
      window.removeEventListener('pointercancel', onWindowPointerUp);
      window.removeEventListener('resize', fitToView);
      canvas.removeEventListener('wheel', onWheel);
      homeRef.current = () => {};
      // Эффект инициализации объявлен выше и на размонтировании очищается
      // первым: приложение и сцена к этому моменту уже могут быть
      // уничтожены. Поэтому проверяем состояние и не трогаем app.stage,
      // если он уже уничтожен.
      try {
        if (!stage.destroyed) {
          stage.off('pointerdown', onPointerDown);
          stage.removeChild(world);
          world.destroy({ children: true });
        }
      } catch {
        // Сцена ушла вместе с приложением — отдельная очистка не нужна.
      }
    };
  }, [app, layout, navigate]);

  return (
    <div
      className="tree-canvas"
      style={{
        position: 'relative',
        minHeight: '420px',
        height: 'clamp(420px, 68vh, 760px)',
        overflow: 'hidden',
        border: '1px solid var(--line)',
        borderRadius: 'var(--radius, 16px)',
        background: '#f5f2eb',
      }}
    >
      <div
        ref={hostRef}
        aria-hidden="true"
        style={{ position: 'absolute', inset: 0 }}
      />

      <div
        style={{
          position: 'absolute',
          top: '0.75rem',
          right: '0.75rem',
          display: 'flex',
          alignItems: 'center',
          gap: '0.5rem',
        }}
      >
        <span
          className="muted"
          style={{
            padding: '0.2rem 0.55rem',
            borderRadius: '999px',
            background: 'rgba(255, 253, 248, 0.9)',
            fontSize: '0.8rem',
          }}
        >
          {Math.round(scale * 100)}%
        </span>
        <button
          type="button"
          style={overlayButtonStyle}
          onClick={() => homeRef.current()}
          disabled={status !== 'ready'}
        >
          ⌂ Домой
        </button>
      </div>

      <p
        role="status"
        style={{
          position: 'absolute',
          left: '0.75rem',
          bottom: '0.75rem',
          margin: 0,
          padding: '0.25rem 0.65rem',
          borderRadius: '999px',
          background: 'rgba(255, 253, 248, 0.9)',
          color: 'var(--ink-soft, #4c5145)',
          fontSize: '0.82rem',
        }}
      >
        показано {layout.shown} из {layout.total}
        {layout.truncated ? ' · срез обрезан' : ''}
      </p>

      <p
        className="muted"
        style={{
          position: 'absolute',
          right: '0.75rem',
          bottom: '0.75rem',
          margin: 0,
          fontSize: '0.78rem',
        }}
      >
        Перетаскивание — сдвиг, колесо — масштаб
      </p>

      {status === 'loading' && (
        <p
          role="status"
          style={{
            position: 'absolute',
            inset: 0,
            display: 'grid',
            placeItems: 'center',
            margin: 0,
            color: 'var(--muted, #74786a)',
          }}
        >
          Готовим сцену…
        </p>
      )}

      {status === 'error' && (
        <p
          role="alert"
          style={{
            position: 'absolute',
            left: '50%',
            top: '50%',
            transform: 'translate(-50%, -50%)',
            margin: 0,
            padding: '0.8rem 1rem',
            borderRadius: '10px',
            background: 'var(--danger-soft, #f8e8e4)',
            color: 'var(--danger, #963d2e)',
          }}
        >
          Не удалось запустить Canvas/WebGL. Показываем список персон.
        </p>
      )}
    </div>
  );
}

export default TreeCanvas;
