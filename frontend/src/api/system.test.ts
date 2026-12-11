import { describe, expect, it } from 'vitest';

import { jsonResponse, stubFetch } from '../test/utils';
import { ApiError } from './client';
import { API_PATHS } from './constants';
import { fetchSystemStatus, systemStatusQueryKey } from './system';

describe('API_PATHS', () => {
  it('lists the gateway endpoints', () => {
    expect(API_PATHS).toEqual({
      systemStatus: '/api/system/status',
    });
  });
});

describe('fetchSystemStatus', () => {
  it('requests the system status endpoint', async () => {
    const report = {
      healthy: true,
      services: [
        {
          name: 'alpha',
          healthy: true,
          version: 'v1',
          commit: 'abc',
          started_at: '2026-11-16T09:30:45Z',
        },
      ],
    };
    const fetchMock = stubFetch();
    fetchMock.mockResolvedValue(jsonResponse(report));

    await expect(fetchSystemStatus()).resolves.toEqual(report);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0][0]).toBe('/api/system/status');
  });

  it('forwards signal to fetch when provided', async () => {
    const controller = new AbortController();
    const fetchMock = stubFetch();
    fetchMock.mockResolvedValue(jsonResponse({ healthy: true, services: [] }));

    await expect(fetchSystemStatus({ signal: controller.signal })).resolves.toEqual({
      healthy: true,
      services: [],
    });
    expect(fetchMock.mock.calls[0][1]?.signal).toBe(controller.signal);
  });

  it.each([
    ['null', null],
    ['empty object', {}],
    ['missing services', { healthy: true }],
    ['non-boolean healthy', { healthy: 'yes', services: [] }],
    ['null services', { healthy: true, services: null }],
  ])(
    'rejects invalid 200 payload (%s) with ApiError(200, invalid_response)',
    async (_name, payload) => {
      stubFetch().mockResolvedValue(jsonResponse(payload));

      let caught: unknown;
      try {
        await fetchSystemStatus();
      } catch (error) {
        caught = error;
      }
      expect(caught).toBeInstanceOf(ApiError);
      expect(caught).toMatchObject({
        status: 200,
        code: 'invalid_response',
      });
    },
  );

  it('propagates ApiError', async () => {
    stubFetch().mockResolvedValue(jsonResponse({ detail: { error: 'internal_error' } }, 500));

    await expect(fetchSystemStatus()).rejects.toMatchObject({
      status: 500,
      code: 'internal_error',
    });
    await expect(fetchSystemStatus()).rejects.toBeInstanceOf(ApiError);
  });

  it('uses a stable query key', () => {
    expect(systemStatusQueryKey).toEqual(['system', 'status']);
  });
});
