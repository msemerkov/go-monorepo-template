import { useQuery } from '@tanstack/react-query';

import { ApiError } from '../api/client';
import { fetchSystemStatus, systemStatusQueryKey, type ServiceStatus } from '../api/system';
import { friendlyDetail } from '../utils/errors';

export const STATUS_REFRESH_INTERVAL_MS = 15_000;

const EMPTY = '—';

function errorText(error: Error): string {
  return friendlyDetail(error instanceof ApiError ? error.code : '');
}

function formatStartedAt(value: string | undefined): string {
  if (!value) {
    return EMPTY;
  }
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? EMPTY : date.toLocaleString();
}

function ServiceRow({ service }: { service: ServiceStatus }) {
  return (
    <tr>
      <td>{service.name}</td>
      <td className={service.healthy ? 'status-up' : 'status-down'}>
        {service.healthy ? 'работает' : 'недоступен'}
      </td>
      <td>{service.version || EMPTY}</td>
      <td>{formatStartedAt(service.started_at)}</td>
    </tr>
  );
}

export function StatusPage() {
  const { data, error } = useQuery({
    queryKey: systemStatusQueryKey,
    queryFn: ({ signal }) => fetchSystemStatus({ signal }),
    refetchInterval: STATUS_REFRESH_INTERVAL_MS,
    retry: false,
  });

  const status =
    data != null && typeof data === 'object' && Array.isArray(data.services) ? data : undefined;

  return (
    <section className="status-page">
      <h1>Состояние системы</h1>
      {error && (
        <p className="status-error" role="alert">
          {errorText(error)}
        </p>
      )}
      {status === undefined ? (
        !error && <p>Загрузка…</p>
      ) : (
        <>
          <p className={status.healthy ? 'status-up' : 'status-down'}>
            {status.healthy ? 'Все сервисы работают' : 'Есть недоступные сервисы'}
          </p>
          <table className="status-table">
            <thead>
              <tr>
                <th>Сервис</th>
                <th>Состояние</th>
                <th>Версия</th>
                <th>Запущен</th>
              </tr>
            </thead>
            <tbody>
              {status.services.map((service) => (
                <ServiceRow key={service.name} service={service} />
              ))}
            </tbody>
          </table>
        </>
      )}
    </section>
  );
}
