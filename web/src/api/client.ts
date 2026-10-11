import type { Problem } from './types.ts';

export const API_BASE = '/api/v1';

// "network": the server did not answer. "unreadable": the answer was not a Problem document.
type ApiErrorKind = 'problem' | 'network' | 'unreadable';

export class ApiError extends Error {
  readonly kind: ApiErrorKind;
  readonly status: number;
  readonly problem: Problem | undefined;

  constructor(kind: ApiErrorKind, status: number, problem?: Problem) {
    super(problem?.detail ?? `API request failed (${kind}, status ${String(status)}).`);
    this.name = 'ApiError';
    this.kind = kind;
    this.status = status;
    this.problem = problem;
  }
}

let accessToken: string | undefined;

// The server opens the UI with the access token in the URL. The UI keeps it in memory
// for the Authorization header and removes it from the address bar, so that it is not bookmarked or shared.
export function takeAccessTokenFromUrl(): void {
  const url = new URL(window.location.href);
  const token = url.searchParams.get('token');
  if (token === null) return;
  accessToken = token;
  url.searchParams.delete('token');
  window.history.replaceState(window.history.state, '', `${url.pathname}${url.search}${url.hash}`);
}

export function authHeaders(): Record<string, string> {
  return accessToken === undefined ? {} : { Authorization: `Bearer ${accessToken}` };
}

function isProblem(value: unknown): value is Problem {
  if (typeof value !== 'object' || value === null) return false;
  const candidate = value as Record<string, unknown>;
  return typeof candidate.detail === 'string' && typeof candidate.status === 'number';
}

export function problemFromBody(status: number, body: string): ApiError {
  try {
    const parsed: unknown = JSON.parse(body);
    if (isProblem(parsed)) return new ApiError('problem', status, parsed);
  } catch {
    // A body that is not JSON is reported as unreadable below.
  }
  return new ApiError('unreadable', status);
}

async function send(method: string, path: string, body?: unknown, accept = 'application/json'): Promise<Response> {
  const headers: Record<string, string> = { ...authHeaders(), Accept: accept };
  const init: RequestInit = { method, headers, credentials: 'same-origin' };
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  let response: Response;
  try {
    response = await fetch(`${API_BASE}${path}`, init);
  } catch {
    throw new ApiError('network', 0);
  }
  if (!response.ok) {
    throw problemFromBody(response.status, await response.text());
  }
  return response;
}

export async function apiJson<T>(method: string, path: string, body?: unknown): Promise<T> {
  const response = await send(method, path, body);
  return (await response.json()) as T;
}

export async function apiNoContent(method: string, path: string): Promise<void> {
  await send(method, path);
}

function fileNameFrom(response: Response, fallback: string): string {
  const disposition = response.headers.get('Content-Disposition') ?? '';
  const match = /filename\*?=(?:UTF-8'')?"?([^";]+)"?/i.exec(disposition);
  return match?.[1] === undefined ? fallback : decodeURIComponent(match[1]);
}

// Streams a file from the API to the browser download folder.
export async function apiDownload(method: string, path: string, fallbackName: string, body?: unknown): Promise<string> {
  const response = await send(method, path, body, '*/*');
  const name = fileNameFrom(response, fallbackName);
  const url = URL.createObjectURL(await response.blob());
  const link = document.createElement('a');
  link.href = url;
  link.download = name;
  document.body.append(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
  return name;
}
