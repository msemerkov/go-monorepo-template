import { apiFetch } from './client';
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

export function fetchSystemStatus(): Promise<SystemStatus> {
  return apiFetch<SystemStatus>(API_PATHS.systemStatus);
}
