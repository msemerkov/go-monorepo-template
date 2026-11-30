export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string) {
    super(code);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

export async function apiFetch<T>(path: string): Promise<T> {
  let response: Response;
  try {
    response = await fetch(path, { headers: { Accept: 'application/json' } });
  } catch {
    throw new ApiError(0, 'network_error');
  }
  if (!response.ok) {
    throw new ApiError(response.status, await errorCode(response));
  }
  return (await response.json()) as T;
}

async function errorCode(response: Response): Promise<string> {
  const fallback = `http_${response.status}`;
  let body: unknown;
  try {
    body = await response.json();
  } catch {
    return fallback;
  }
  if (typeof body !== 'object' || body === null || !('detail' in body)) {
    return fallback;
  }
  const { detail } = body;
  if (typeof detail === 'string') {
    return detail;
  }
  if (typeof detail === 'object' && detail !== null && 'error' in detail) {
    return typeof detail.error === 'string' ? detail.error : fallback;
  }
  return fallback;
}
