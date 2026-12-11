import { describe, expect, it, vi } from 'vitest';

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

  it('forwards init options and signal while preserving Accept: application/json', async () => {
    const controller = new AbortController();
    const fetchMock = stubFetch();
    fetchMock.mockResolvedValue(jsonResponse({ ok: true }));

    await expect(
      apiFetch<{ ok: boolean }>('/api/healthz', {
        method: 'POST',
        signal: controller.signal,
        headers: { 'X-Test': '1' },
      }),
    ).resolves.toEqual({ ok: true });

    const [, init] = fetchMock.mock.calls[0];
    expect(init?.method).toBe('POST');
    expect(init?.signal).toBe(controller.signal);
    const headers = new Headers(init?.headers);
    expect(headers.get('Accept')).toBe('application/json');
    expect(headers.get('X-Test')).toBe('1');
  });

  it('respects an explicit Accept header from init', async () => {
    const fetchMock = stubFetch();
    fetchMock.mockResolvedValue(jsonResponse({ ok: true }));

    await expect(
      apiFetch<{ ok: boolean }>('/api/healthz', {
        headers: { Accept: 'text/plain', 'X-Test': '1' },
      }),
    ).resolves.toEqual({ ok: true });

    const [, init] = fetchMock.mock.calls[0];
    const headers = new Headers(init?.headers);
    expect(headers.get('Accept')).toBe('text/plain');
    expect(headers.get('X-Test')).toBe('1');
  });

  it.each([204, 205])(
    'returns undefined for HTTP %i without calling response.json()',
    async (status) => {
      const response = new Response(null, { status });
      const jsonSpy = vi.spyOn(response, 'json');
      stubFetch().mockResolvedValue(response);

      await expect(apiFetch<void>('/api/system/status')).resolves.toBeUndefined();
      expect(jsonSpy).not.toHaveBeenCalled();
    },
  );

  it('wraps an invalid JSON 2xx response into ApiError(status, invalid_response)', async () => {
    stubFetch().mockResolvedValue(new Response('not json', { status: 200 }));

    const error = await captureError(apiFetch('/api/system/status'));
    expect(error.status).toBe(200);
    expect(error.code).toBe('invalid_response');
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
    ['an empty string detail', { detail: '' }, 400],
    ['an empty string detail.error', { detail: { error: '' } }, 503],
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

  it.each([
    ['DOMException AbortError', new DOMException('Aborted', 'AbortError')],
    ['Error with name AbortError', Object.assign(new Error('Aborted'), { name: 'AbortError' })],
  ])('rethrows %s without wrapping into network_error', async (_name, abortError) => {
    stubFetch().mockRejectedValue(abortError);

    let caught: unknown;
    try {
      await apiFetch('/api/system/status');
    } catch (error) {
      caught = error;
    }
    expect(caught).toBe(abortError);
    expect(caught).not.toBeInstanceOf(ApiError);
  });
});
