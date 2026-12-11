import { ApiError, apiFetch } from './client';
import { API_PATHS } from './constants';

export interface ServiceStatus {
  name: string;
  healthy: boolean;
  version?: string;
  commit?: string;
  started_at?: string;
}

export interface SystemStatus {
  healthy: boolean;
  services: ServiceStatus[];
}

export const systemStatusQueryKey = ['system', 'status'] as const;

function isSystemStatus(value: unknown): value is SystemStatus {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const record = value as Record<string, unknown>;
  return typeof record.healthy === 'boolean' && Array.isArray(record.services);
}

export async function fetchSystemStatus(options?: { signal?: AbortSignal }): Promise<SystemStatus> {
  const data = await apiFetch<unknown>(
    API_PATHS.systemStatus,
    options?.signal ? { signal: options.signal } : undefined,
  );
  if (!isSystemStatus(data)) {
    throw new ApiError(200, 'invalid_response');
  }
  return data;
}
