/**
 * Доступен ли WebGL в текущем окружении.
 *
 * Канвас дерева грузится лениво и только после этой проверки. В jsdom (и в
 * браузере без WebGL) проверка возвращает false, страница показывает
 * доступный fallback-список персон вместо сцены. Исключение из
 * `getContext` тоже считается отсутствием WebGL: сцену нельзя создать.
 */
export function canUseWebGL(): boolean {
  if (typeof document === 'undefined') {
    return false;
  }
  try {
    const canvas = document.createElement('canvas');
    const context = canvas.getContext('webgl2') ?? canvas.getContext('webgl');
    return context !== null;
  } catch {
    return false;
  }
}
