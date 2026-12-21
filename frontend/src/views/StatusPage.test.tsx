import { act, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import type { SystemStatus } from '../api/system';
import { systemStatusQueryKey } from '../api/system';
import { createTestQueryClient, jsonResponse, renderWithQuery, stubFetch } from '../test/utils';
import { FALLBACK_MESSAGE, friendlyDetail } from '../utils/errors';
import { STATUS_REFRESH_INTERVAL_MS, StatusPage } from './StatusPage';

const STARTED_AT = '2026-11-16T09:30:45Z';

const healthyReport: SystemStatus = {
  healthy: true,
  services: [
    { name: 'alpha', healthy: true, version: 'v1.0.0', commit: 'abc1234', started_at: STARTED_AT },
    { name: 'bravo', healthy: true, version: 'v1.0.1', commit: 'def5678', started_at: STARTED_AT },
  ],
};

const degradedReport: SystemStatus = {
  healthy: false,
  services: [
    { name: 'alpha', healthy: true, version: 'v1.0.0', commit: 'abc1234', started_at: STARTED_AT },
    { name: 'delta', healthy: false },
  ],
};

function rowOf(name: string): HTMLElement[] {
  const row = screen.getByRole('cell', { name }).closest('tr');
  expect(row).not.toBeNull();
  return within(row as HTMLElement)
    .getAllByRole('cell')
    .map((cell) => cell as HTMLElement);
}

describe('StatusPage', () => {
  it('refreshes every 15 seconds', () => {
    expect(STATUS_REFRESH_INTERVAL_MS).toBe(15_000);
  });

  it('shows the loading state while the first request is in flight', () => {
    stubFetch().mockReturnValue(new Promise<Response>(() => {}));
    renderWithQuery(<StatusPage />);

    expect(screen.getByRole('heading', { name: 'Состояние системы' })).toBeInTheDocument();
    expect(screen.getByText('Загрузка…')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('requests the system status endpoint', async () => {
    const fetchMock = stubFetch();
    fetchMock.mockResolvedValue(jsonResponse(healthyReport));
    renderWithQuery(<StatusPage />);

    await screen.findByText('Все сервисы работают');
    expect(fetchMock.mock.calls[0][0]).toBe('/api/system/status');
  });

  it('shows a healthy summary and a row per service', async () => {
    stubFetch().mockResolvedValue(jsonResponse(healthyReport));
    renderWithQuery(<StatusPage />);

    expect(await screen.findByText('Все сервисы работают')).toBeInTheDocument();
    expect(screen.queryByText('Загрузка…')).not.toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();

    const headers = screen.getAllByRole('columnheader').map((h) => h.textContent);
    expect(headers).toEqual(['Сервис', 'Состояние', 'Версия', 'Запущен']);

    const rows = within(screen.getByRole('table')).getAllByRole('row');
    expect(rows).toHaveLength(1 + healthyReport.services.length);

    const alpha = rowOf('alpha');
    expect(alpha.map((c) => c.textContent)).toEqual([
      'alpha',
      'работает',
      'v1.0.0',
      new Date(STARTED_AT).toLocaleString(),
    ]);
    expect(rowOf('bravo')[2]).toHaveTextContent('v1.0.1');
  });

  it('shows a degraded summary and dashes for missing optional fields', async () => {
    stubFetch().mockResolvedValue(jsonResponse(degradedReport));
    renderWithQuery(<StatusPage />);

    expect(await screen.findByText('Есть недоступные сервисы')).toBeInTheDocument();
    expect(screen.queryByText('Все сервисы работают')).not.toBeInTheDocument();
    expect(rowOf('delta').map((c) => c.textContent)).toEqual(['delta', 'недоступен', '—', '—']);
    expect(rowOf('alpha')[1]).toHaveTextContent('работает');
  });

  it('shows dashes for empty or unparsable optional values', async () => {
    stubFetch().mockResolvedValue(
      jsonResponse({
        healthy: true,
        services: [{ name: 'echo', healthy: true, version: '', started_at: 'not-a-date' }],
      }),
    );
    renderWithQuery(<StatusPage />);

    await screen.findByText('Все сервисы работают');
    expect(rowOf('echo').map((c) => c.textContent)).toEqual(['echo', 'работает', '—', '—']);
  });

  it('tolerates unknown extra fields in the response', async () => {
    stubFetch().mockResolvedValue(
      jsonResponse({
        healthy: true,
        region: 'eu',
        services: [{ name: 'foxtrot', healthy: true, version: 'v2', uptime: 5 }],
      }),
    );
    renderWithQuery(<StatusPage />);

    await screen.findByText('Все сервисы работают');
    expect(rowOf('foxtrot').map((c) => c.textContent)).toEqual(['foxtrot', 'работает', 'v2', '—']);
  });

  it('shows the friendly error when the first request fails', async () => {
    stubFetch().mockResolvedValue(jsonResponse({ detail: { error: 'not_ready' } }, 503));
    renderWithQuery(<StatusPage />);

    expect(await screen.findByRole('alert')).toHaveTextContent(friendlyDetail('not_ready'));
    expect(screen.queryByText('Загрузка…')).not.toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('shows the network error text when the gateway is unreachable', async () => {
    stubFetch().mockRejectedValue(new TypeError('Failed to fetch'));
    renderWithQuery(<StatusPage />);

    expect(await screen.findByRole('alert')).toHaveTextContent(friendlyDetail('network_error'));
  });

  it('shows the fallback text for an unknown error code', async () => {
    stubFetch().mockResolvedValue(jsonResponse({ detail: { error: 'teapot' } }, 418));
    renderWithQuery(<StatusPage />);

    expect(await screen.findByRole('alert')).toHaveTextContent(FALLBACK_MESSAGE);
  });

  it('shows the fallback text for an invalid JSON 200 response', async () => {
    stubFetch().mockResolvedValue(new Response('not json', { status: 200 }));
    renderWithQuery(<StatusPage />);

    expect(await screen.findByRole('alert')).toHaveTextContent(FALLBACK_MESSAGE);
    expect(screen.queryByText('Загрузка…')).not.toBeInTheDocument();
  });

  it('shows the fallback text for an error that is not an ApiError', async () => {
    stubFetch().mockRejectedValue(Object.assign(new Error('Aborted'), { name: 'AbortError' }));
    renderWithQuery(<StatusPage />);

    expect(await screen.findByRole('alert')).toHaveTextContent(FALLBACK_MESSAGE);
    expect(screen.queryByText('Загрузка…')).not.toBeInTheDocument();
  });

  it.each([
    ['null', null],
    ['missing services', { healthy: true }],
    ['null service', { healthy: true, services: [null] }],
  ])('shows the fallback alert when 200 JSON payload is malformed (%s)', async (_name, payload) => {
    stubFetch().mockResolvedValue(jsonResponse(payload));
    renderWithQuery(<StatusPage />);

    expect(await screen.findByRole('alert')).toHaveTextContent(FALLBACK_MESSAGE);
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
    expect(screen.queryByText('Загрузка…')).not.toBeInTheDocument();
  });

  it.each([
    ['null', null],
    ['missing services', { healthy: true }],
    ['null service', { healthy: true, services: [null] }],
  ])(
    'does not throw when pre-populated query cache contains malformed data (%s)',
    (_name, cachedData) => {
      const client = createTestQueryClient();
      client.setQueryData(systemStatusQueryKey, cachedData);
      stubFetch().mockReturnValue(new Promise<Response>(() => {}));

      renderWithQuery(<StatusPage />, client);

      expect(screen.getByRole('heading', { name: 'Состояние системы' })).toBeInTheDocument();
      expect(screen.queryByRole('table')).not.toBeInTheDocument();
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    },
  );

  it('shows the error above the last data when a refresh fails', async () => {
    const fetchMock = stubFetch();
    fetchMock.mockResolvedValueOnce(jsonResponse(healthyReport));
    const { client } = renderWithQuery(<StatusPage />);
    await screen.findByText('Все сервисы работают');

    fetchMock.mockResolvedValueOnce(jsonResponse({ detail: { error: 'internal_error' } }, 500));
    await act(async () => {
      await client.refetchQueries({ queryKey: systemStatusQueryKey });
    });

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(friendlyDetail('internal_error'));
    expect(screen.getByText('Все сервисы работают')).toBeInTheDocument();
    expect(rowOf('alpha')[2]).toHaveTextContent('v1.0.0');
    const table = screen.getByRole('table');
    expect(alert.compareDocumentPosition(table) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByText('Загрузка…')).not.toBeInTheDocument();
  });

  it('keeps the last valid rows through a malformed refresh and recovers on the next poll', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    stubFetch()
      .mockResolvedValueOnce(jsonResponse(healthyReport))
      .mockResolvedValueOnce(jsonResponse({ healthy: false, services: [null] }))
      .mockResolvedValueOnce(
        jsonResponse({
          healthy: false,
          services: [
            { name: 'delta', healthy: false, version: null, commit: null, started_at: null },
          ],
        }),
      );
    renderWithQuery(<StatusPage />);
    await screen.findByText('Все сервисы работают');

    await act(async () => {
      await vi.advanceTimersByTimeAsync(STATUS_REFRESH_INTERVAL_MS);
    });
    expect(await screen.findByRole('alert')).toHaveTextContent(FALLBACK_MESSAGE);
    expect(rowOf('alpha')[2]).toHaveTextContent('v1.0.0');

    await act(async () => {
      await vi.advanceTimersByTimeAsync(STATUS_REFRESH_INTERVAL_MS);
    });
    await screen.findByText('Есть недоступные сервисы');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.queryByText('alpha')).not.toBeInTheDocument();
    expect(rowOf('delta').map((cell) => cell.textContent)).toEqual([
      'delta',
      'недоступен',
      '—',
      '—',
    ]);
  });

  it('polls the status every 15 seconds', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const fetchMock = stubFetch();
    fetchMock.mockResolvedValueOnce(jsonResponse(healthyReport));
    fetchMock.mockResolvedValueOnce(jsonResponse(degradedReport));
    renderWithQuery(<StatusPage />);

    await screen.findByText('Все сервисы работают');
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(STATUS_REFRESH_INTERVAL_MS - 1_000);
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1_000);
    });
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(await screen.findByText('Есть недоступные сервисы')).toBeInTheDocument();
  });
});
