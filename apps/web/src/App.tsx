import { Navigate, Route, Routes } from 'react-router-dom';
import { RequireAuth } from './auth/RequireAuth';
import { Layout } from './components/Layout';
import { LoginPage } from './pages/LoginPage';
import { NotFoundPage } from './pages/NotFoundPage';
import { PersonPage } from './pages/PersonPage';
import { TreeCanvasPage } from './pages/TreeCanvasPage';
import { TreePage } from './pages/TreePage';
import { TreesPage } from './pages/TreesPage';

/** Маршруты приложения. Защищённые экраны живут внутри общего Layout. */
export function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route
        element={
          <RequireAuth>
            <Layout />
          </RequireAuth>
        }
      >
        <Route path="/" element={<Navigate to="/trees" replace />} />
        <Route path="/trees" element={<TreesPage />} />
        <Route path="/trees/:treeId" element={<TreePage />} />
        <Route path="/trees/:treeId/tree" element={<TreeCanvasPage />} />
        <Route path="/persons/:personId" element={<PersonPage />} />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  );
}
