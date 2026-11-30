import { describe, expect, it } from 'vitest';

import { jsonResponse, stubFetch } from '../test/utils';
import { ApiError, apiFetch } from './client';

async function captureError(promise: Promise<unknown>): Promise<ApiError> {
  try {
    await promise;
  } catch (error) {
    expect(error).toBeInstanceOf(ApiError);
    return error as ApiError;
  }
  throw new Error('expected apiFetch to reject');
}

describe('ApiError', () => {
  it('carries status and code', () => {
    const error = new ApiError(503, 'not_ready');
    expect(error).toBeInstanceOf(Error);
    expect(error.name).toBe('ApiError');
    expect(error.status).toBe(503);
    expect(error.code).toBe('not_ready');
    expect(error.message).toBe('not_ready');
  });
});

describe('apiFetch', () => {
  it('returns the parsed JSON body of a 2xx response', async () => {
    const fetchMock = stubFetch();
    fetchMock.mockResolvedValue(jsonResponse({ status: 'ok' }));

    await expect(apiFetch<{ status: string }>('/api/healthz')).resolves.toEqual({ status: 'ok' });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [path, init] = fetchMock.mock.calls[0];
    expect(path).toBe('/api/healthz');
    expect(init?.headers).toEqual({ Accept: 'application/json' });
  });

  it('takes the code from an object detail', async () => {
    stubFetch().mockResolvedValue(jsonResponse({ detail: { error: 'not_ready' } }, 503));

    const error = await captureError(apiFetch('/api/system/status'));
    expect(error.status).toBe(503);
    expect(error.code).toBe('not_ready');
  });

  it('takes the code from a string detail (legacy form)', async () => {
    stubFetch().mockResolvedValue(jsonResponse({ detail: 'session_expired' }, 401));

    const error = await captureError(apiFetch('/api/system/status'));
    expect(error.status).toBe(401);
    expect(error.code).toBe('session_expired');
  });

  it.each([
    ['an empty object', {}, 500],
    ['detail without error', { detail: { message: 'x' } }, 400],
    ['a non-string detail.error', { detail: { error: 42 } }, 422],
    ['a null detail', { detail: null }, 409],
    ['a numeric detail', { detail: 7 }, 418],
    ['a JSON null body', null, 502],
    ['a JSON string body', 'oops', 503],
  ])('falls back to http_<status> for %s', async (_name, body, status) => {
    stubFetch().mockResolvedValue(jsonResponse(body, status));

    const error = await captureError(apiFetch('/api/system/status'));
    expect(error.status).toBe(status);
    expect(error.code).toBe(`http_${status}`);
  });

  it('falls back to http_<status> for a non-JSON body', async () => {
    stubFetch().mockResolvedValue(new Response('<html>Bad Gateway</html>', { status: 502 }));

    const error = await captureError(apiFetch('/api/system/status'));
    expect(error.status).toBe(502);
    expect(error.code).toBe('http_502');
  });

  it('falls back to http_<status> for an empty body', async () => {
    stubFetch().mockResolvedValue(new Response(null, { status: 404 }));

    const error = await captureError(apiFetch('/api/nope'));
    expect(error.status).toBe(404);
    expect(error.code).toBe('http_404');
  });

  it('reports a network failure as network_error with status 0', async () => {
    stubFetch().mockRejectedValue(new TypeError('Failed to fetch'));

    const error = await captureError(apiFetch('/api/system/status'));
    expect(error.status).toBe(0);
    expect(error.code).toBe('network_error');
  });
});
