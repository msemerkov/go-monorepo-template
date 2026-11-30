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
