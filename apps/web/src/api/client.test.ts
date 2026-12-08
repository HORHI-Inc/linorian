import { describe, expect, it } from 'vitest';
import { ApiError, createTree, listTrees, me } from './client';
import { jsonResponse, stubFetch } from '../test/http';

const TREE = {
  id: '11111111-1111-1111-1111-111111111111',
  name: 'Романовы',
  ownerUserId: '22222222-2222-2222-2222-222222222222',
  visibility: 'private' as const,
};

describe('apiFetch', () => {
  it('разбирает успешный ответ и отправляет cookie сессии', async () => {
    const fetchMock = stubFetch(() => jsonResponse({ trees: [TREE] }));

    await expect(listTrees()).resolves.toEqual([TREE]);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/trees',
      expect.objectContaining({ credentials: 'include' }),
    );
  });

  it('превращает ошибку контракта в ApiError с кодом и сообщением', async () => {
    stubFetch(() =>
      jsonResponse(
        { error: { code: 'unauthorized', message: 'требуется вход' } },
        401,
      ),
    );

    await expect(me()).rejects.toMatchObject({
      name: 'ApiError',
      status: 401,
      code: 'unauthorized',
      message: 'требуется вход',
    });
    await expect(me()).rejects.toBeInstanceOf(ApiError);
  });

  it('создаёт дерево POST-запросом с JSON-телом', async () => {
    const fetchMock = stubFetch(() => jsonResponse(TREE, 201));

    await expect(createTree('Романовы')).resolves.toEqual(TREE);

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/trees',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ name: 'Романовы' }),
        credentials: 'include',
      }),
    );
  });
});
