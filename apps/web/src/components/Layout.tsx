import { useState } from 'react';
import { Link, NavLink, Outlet, useNavigate } from 'react-router-dom';
import { useAuth } from '../auth/AuthContext';

/** Общий каркас защищённых экранов: шапка с навигацией, содержимое, подвал. */
export function Layout() {
  const { user, logout } = useAuth();
  const navigate = useNavigate();
  const [leaving, setLeaving] = useState(false);

  async function handleLogout() {
    setLeaving(true);
    await logout();
    navigate('/login', { replace: true });
  }

  const userName =
    user?.displayName !== undefined && user.displayName.trim() !== ''
      ? user.displayName
      : user?.email;

  return (
    <div className="app-shell">
      <header className="app-header">
        <Link className="brand" to="/trees" aria-label="LINORIAN — на главную">
          <span className="brand-mark" aria-hidden="true">
            L
          </span>
          <span className="brand-text">
            <span className="brand-name">LINORIAN</span>
            <span className="brand-sub">Family &amp; Lineage</span>
          </span>
        </Link>

        <nav className="app-nav" aria-label="Основная навигация">
          <NavLink
            to="/trees"
            className={({ isActive }) => `nav-link${isActive ? ' nav-link--active' : ''}`}
          >
            Мои деревья
          </NavLink>
        </nav>

        <div className="app-user">
          {userName !== undefined && userName.trim() !== '' && (
            <span className="app-user-name" title={user?.email}>
              {userName}
            </span>
          )}
          <button
            className="button button--ghost button--small"
            type="button"
            onClick={() => void handleLogout()}
            disabled={leaving}
          >
            {leaving ? 'Выходим…' : 'Выйти'}
          </button>
        </div>
      </header>

      <main className="app-main">
        <Outlet />
      </main>

      <footer className="app-footer">
        <span>LINORIAN · Family &amp; Lineage</span>
        <span>Открытая генеалогическая платформа</span>
      </footer>
    </div>
  );
}
