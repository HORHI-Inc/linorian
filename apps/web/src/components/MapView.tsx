import { useCallback, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import type { Map as MapLibreMap } from 'maplibre-gl';
import 'maplibre-gl/dist/maplibre-gl.css';
import { listMapPoints } from '../api/research';
import type { MapPoint } from '../api/types';
import { humanErrorMessage } from '../lib/errors';
import { PLACE_KIND_LABELS } from '../lib/research';

/** Подпись и ссылка на условия использования тайлов OSM. */
const OSM_ATTRIBUTION = '© OpenStreetMap contributors';
const OSM_COPYRIGHT_URL = 'https://www.openstreetmap.org/copyright';
const OSM_TILE_URL = 'https://tile.openstreetmap.org/{z}/{x}/{y}.png';

/**
 * Стиль карты задаётся объектом прямо в компоненте: без внешнего style.json,
 * без API-ключа и без обращения к чужому серверу стилей. Провайдер тайлов
 * заменяется здесь же — остальной код о нём не знает.
 */
const OSM_RASTER_STYLE = {
  version: 8 as const,
  sources: {
    osm: {
      type: 'raster' as const,
      tiles: [OSM_TILE_URL],
      tileSize: 256,
      maxzoom: 19,
      attribution: OSM_ATTRIBUTION,
    },
  },
  layers: [{ id: 'osm', type: 'raster' as const, source: 'osm' }],
};

/**
 * Есть ли в окружении WebGL. В jsdom (тесты) глобального конструктора нет,
 * поэтому карта не инициализируется и вместо неё показывается список точек.
 */
function webglAvailable(): boolean {
  if (typeof window === 'undefined') {
    return false;
  }
  const candidate = window as Window & {
    WebGLRenderingContext?: unknown;
    WebGL2RenderingContext?: unknown;
  };
  return (
    typeof candidate.WebGLRenderingContext !== 'undefined' ||
    typeof candidate.WebGL2RenderingContext !== 'undefined'
  );
}

/** Содержимое попапа: название, вид места и ссылка на карточку. */
function popupContent(point: MapPoint): HTMLElement {
  const root = document.createElement('div');
  root.className = 'map-popup';

  const title = document.createElement('strong');
  title.className = 'map-popup-title';
  title.textContent = point.display.trim() === '' ? 'Место' : point.display;
  root.append(title);

  const kind = document.createElement('span');
  kind.className = 'map-popup-kind';
  kind.textContent = PLACE_KIND_LABELS[point.kind];
  root.append(kind);

  const link = document.createElement('a');
  link.className = 'map-popup-link';
  link.href = `/places/${encodeURIComponent(point.id)}`;
  link.textContent = 'Открыть место →';
  root.append(link);

  return root;
}

function pointCoordinates(point: MapPoint): string {
  return `${point.latitude.toFixed(5)}, ${point.longitude.toFixed(5)}`;
}

interface MapViewProps {
  treeId: string;
}

/**
 * Карта мест дерева. Точки приходят из `GET /trees/{treeId}/map`, маркеры
 * открывают попап с названием и ссылкой на карточку места.
 *
 * MapLibre грузится лениво и только при наличии WebGL: в jsdom и старых
 * браузерах вместо холста показывается доступный список мест со ссылками.
 */
export function MapView({ treeId }: MapViewProps) {
  const [points, setPoints] = useState<MapPoint[] | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [mapFailed, setMapFailed] = useState(false);
  const [webgl] = useState(webglAvailable);
  const containerRef = useRef<HTMLDivElement | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setPoints(await listMapPoints(treeId));
    } catch (cause) {
      setPoints(null);
      setError(humanErrorMessage(cause, 'Не удалось загрузить точки карты.'));
    } finally {
      setLoading(false);
    }
  }, [treeId]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!webgl || points === null || points.length === 0) {
      return;
    }
    const container = containerRef.current;
    if (container === null) {
      return;
    }

    let cancelled = false;
    let map: MapLibreMap | null = null;

    void import('maplibre-gl')
      .then((maplibre) => {
        if (cancelled) {
          return;
        }

        map = new maplibre.Map({
          container,
          style: OSM_RASTER_STYLE,
          center: [points[0].longitude, points[0].latitude],
          zoom: 5,
          attributionControl: { compact: true },
        });
        map.addControl(new maplibre.NavigationControl({ showCompass: false }), 'top-right');

        const bounds = new maplibre.LngLatBounds();
        for (const point of points) {
          bounds.extend([point.longitude, point.latitude]);
          const popup = new maplibre.Popup({ offset: 18 }).setDOMContent(popupContent(point));
          new maplibre.Marker({ color: '#2f5d50' })
            .setLngLat([point.longitude, point.latitude])
            .setPopup(popup)
            .addTo(map);
        }
        map.fitBounds(bounds, { padding: 48, maxZoom: 9, duration: 0 });
      })
      .catch(() => {
        if (!cancelled) {
          setMapFailed(true);
        }
      });

    return () => {
      cancelled = true;
      map?.remove();
      map = null;
    };
  }, [webgl, points]);

  const showFallback = !webgl || mapFailed;

  return (
    <section className="map-section" id="map" aria-labelledby="map-title">
      <div className="section-header">
        <h2 id="map-title">Карта мест</h2>
        {points !== null && !loading && error === null && (
          <span className="count-badge">{points.length}</span>
        )}
      </div>

      {loading && (
        <p className="state" role="status">
          Загружаем карту…
        </p>
      )}

      {!loading && error !== null && (
        <div className="alert alert--error" role="alert">
          <p>{error}</p>
          <button className="button button--ghost" type="button" onClick={() => void load()}>
            Повторить
          </button>
        </div>
      )}

      {!loading && error === null && points !== null && points.length === 0 && (
        <div className="empty-state">
          <h3>На карте пока нет мест</h3>
          <p>
            Добавьте место с координатами — оно появится здесь маркером.
          </p>
        </div>
      )}

      {!loading && error === null && points !== null && points.length > 0 && (
        <>
          {showFallback ? (
            <p className="alert alert--info" role="status">
              Карта недоступна в этом окружении — показан список мест.
            </p>
          ) : (
            <div
              className="map-canvas"
              ref={containerRef}
              role="application"
              aria-label="Карта мест дерева"
            />
          )}

          <ul
            className="map-point-list"
            aria-label={showFallback ? 'Места на карте' : 'Все места с координатами'}
          >
            {points.map((point) => (
              <li className="map-point" key={point.id}>
                <Link className="map-point-link" to={`/places/${encodeURIComponent(point.id)}`}>
                  <span className="map-point-name">
                    {point.display.trim() === '' ? 'Место' : point.display}
                  </span>
                  <span className="map-point-meta">
                    <span className="badge badge--soft">{PLACE_KIND_LABELS[point.kind]}</span>
                    <span>{pointCoordinates(point)}</span>
                  </span>
                </Link>
              </li>
            ))}
          </ul>

          <p className="map-attribution">
            Тайлы и данные:{' '}
            <a href={OSM_COPYRIGHT_URL} target="_blank" rel="noreferrer">
              {OSM_ATTRIBUTION}
            </a>
          </p>
        </>
      )}
    </section>
  );
}
