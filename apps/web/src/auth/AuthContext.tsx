import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import { ApiError, login as apiLogin, logout as apiLogout, me } from '../api/client';
import type { User } from '../api/types';

interface AuthContextValue {
  /** Текущий пользователь или null, если сессии нет. */
  user: User | null;
  /** Идёт первичная проверка сессии. */
  loading: boolean;
  /** Ошибка проверки сессии, не связанная с отсутствием входа. */
  error: string | null;
  login: (email: string, password: string) => Promise<void>;
  logout: () => Promise<void>;
  refresh: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

/**
 * Состояние входа на всё приложение.
 *
 * При старте вызывает `GET /users/me`: 401 означает «гость», всё остальное —
 * ошибку связи с API, которую видно на экране входа. Cookie сессии
 * HttpOnly, поэтому другого способа узнать пользователя у клиента нет.
 */
export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const refresh = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const current = await me();
      setUser(current);
    } catch (cause) {
      setUser(null);
      if (cause instanceof ApiError && cause.status === 401) {
        return;
      }
      setError(cause instanceof Error ? cause.message : 'Не удалось проверить сессию.');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const login = useCallback(async (email: string, password: string) => {
    const current = await apiLogin(email, password);
    setUser(current);
    setError(null);
  }, []);

  const logout = useCallback(async () => {
    try {
      await apiLogout();
    } catch {
      // Сессия могла уже истечь; локальное состояние всё равно чистим.
    }
    setUser(null);
  }, []);

  const value = useMemo<AuthContextValue>(
    () => ({ user, loading, error, login, logout, refresh }),
    [user, loading, error, login, logout, refresh],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

/** Доступ к состоянию входа; вне AuthProvider — ошибка разработчика. */
export function useAuth(): AuthContextValue {
  const value = useContext(AuthContext);
  if (value === null) {
    throw new Error('useAuth используется вне AuthProvider');
  }
  return value;
}
