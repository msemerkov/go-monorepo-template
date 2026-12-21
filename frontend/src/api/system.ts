import { ApiError, apiFetch } from './client';
import { API_PATHS } from './constants';

export interface ServiceStatus {
  name: string;
  healthy: boolean;
  version?: string | null;
  commit?: string | null;
  started_at?: string | null;
}

export interface SystemStatus {
  healthy: boolean;
  services: ServiceStatus[];
}

export const systemStatusQueryKey = ['system', 'status'] as const;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isOptionalString(value: unknown): boolean {
  return value == null || typeof value === 'string';
}

function isServiceStatus(value: unknown): value is ServiceStatus {
  return (
    isRecord(value) &&
    typeof value.name === 'string' &&
    typeof value.healthy === 'boolean' &&
    isOptionalString(value.version) &&
    isOptionalString(value.commit) &&
    isOptionalString(value.started_at)
  );
}

export function isSystemStatus(value: unknown): value is SystemStatus {
  return (
    isRecord(value) &&
    typeof value.healthy === 'boolean' &&
    Array.isArray(value.services) &&
    value.services.every(isServiceStatus)
  );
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
