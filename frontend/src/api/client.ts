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

function buildHeaders(initHeaders: HeadersInit | undefined): HeadersInit {
  if (initHeaders === undefined) {
    return { Accept: 'application/json' };
  }
  const headers = new Headers(initHeaders);
  if (!headers.has('Accept')) {
    headers.set('Accept', 'application/json');
  }
  return headers;
}

export async function apiFetch<T>(path: string, init?: RequestInit): Promise<T> {
  let response: Response;
  try {
    response = await fetch(path, { ...init, headers: buildHeaders(init?.headers) });
  } catch (error) {
    if ((error instanceof Error || error instanceof DOMException) && error.name === 'AbortError') {
      throw error;
    }
    throw new ApiError(0, 'network_error');
  }
  if (!response.ok) {
    throw new ApiError(response.status, await errorCode(response));
  }
  if (response.status === 204 || response.status === 205) {
    return undefined as T;
  }
  try {
    return (await response.json()) as T;
  } catch {
    throw new ApiError(response.status, 'invalid_response');
  }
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
    return detail !== '' ? detail : fallback;
  }
  if (typeof detail === 'object' && detail !== null && 'error' in detail) {
    return typeof detail.error === 'string' && detail.error !== '' ? detail.error : fallback;
  }
  return fallback;
}
