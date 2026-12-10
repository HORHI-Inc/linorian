import { Navigate, Route, Routes } from 'react-router-dom';
import { RequireAuth } from './auth/RequireAuth';
import { Layout } from './components/Layout';
import { LoginPage } from './pages/LoginPage';
import { MediaPage } from './pages/MediaPage';
import { NotFoundPage } from './pages/NotFoundPage';
import { PersonFormPage } from './pages/PersonFormPage';
import { PersonPage } from './pages/PersonPage';
import { PlacePage } from './pages/PlacePage';
import { PlacesPage } from './pages/PlacesPage';
import { RegisterPage } from './pages/RegisterPage';
import { SourcePage } from './pages/SourcePage';
import { SourcesPage } from './pages/SourcesPage';
import { TreeCanvasPage } from './pages/TreeCanvasPage';
import { TreePage } from './pages/TreePage';
import { TreesPage } from './pages/TreesPage';

/** Маршруты приложения. Защищённые экраны живут внутри общего Layout. */
export function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/register" element={<RegisterPage />} />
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
        <Route path="/trees/:treeId/persons/new" element={<PersonFormPage />} />
        <Route path="/trees/:treeId/sources" element={<SourcesPage />} />
        <Route path="/trees/:treeId/media" element={<MediaPage />} />
        <Route path="/trees/:treeId/places" element={<PlacesPage />} />
        <Route path="/sources/:sourceId" element={<SourcePage />} />
        <Route path="/places/:placeId" element={<PlacePage />} />
        <Route path="/persons/:personId" element={<PersonPage />} />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  );
}
