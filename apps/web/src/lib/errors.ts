import { ApiError } from '../api/client';

/**
 * Человеческое сообщение об ошибке для экрана.
 *
 * ApiError уже содержит русское сообщение от сервера (или наше сетевое),
 * поэтому его показываем как есть; остальное заменяем запасным текстом,
 * чтобы наружу не попали технические подробности.
 */
export function humanErrorMessage(
  cause: unknown,
  fallback = 'Не удалось выполнить запрос. Повторите попытку.',
): string {
  if (cause instanceof ApiError && cause.message.trim() !== '') {
    return cause.message;
  }
  return fallback;
}
