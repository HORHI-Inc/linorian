import type { Role } from '../api/types';

/** Подписи ролей участия для интерфейса. */
export const ROLE_LABELS: Record<Role, string> = {
  tree_admin: 'Администратор',
  editor: 'Редактор',
  researcher: 'Исследователь',
  viewer: 'Читатель',
};
