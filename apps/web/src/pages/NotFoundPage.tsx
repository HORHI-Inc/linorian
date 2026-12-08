import { Link } from 'react-router-dom';

/** Страница для неизвестных адресов. */
export function NotFoundPage() {
  return (
    <div className="page">
      <div className="empty-state">
        <p className="eyebrow">404</p>
        <h1>Страница не найдена</h1>
        <p>Такого адреса в LINORIAN нет. Вернитесь к списку деревьев.</p>
        <Link className="button button--primary" to="/trees">
          Мои деревья
        </Link>
      </div>
    </div>
  );
}
