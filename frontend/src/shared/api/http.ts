export const apiBase = import.meta.env.VITE_API_BASE || "";

export function websocketURL(path: string) {
  const base = apiBase || window.location.origin;
  const url = new URL(`${base}${path}`, window.location.href);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  return url.toString();
}

export function runtimeStreamURL() {
  return websocketURL("/api/runtime/stream");
}

export function runtimeMonitorStreamURL() {
  return websocketURL("/api/runtime/monitor/stream");
}

export function notificationStreamURL() {
  return websocketURL("/api/notifications/stream");
}

export function executorMetricsStreamURL() {
  return websocketURL("/api/executors/metrics/stream");
}

export function executorStateStreamURL() {
  return websocketURL("/api/executors/state/stream");
}

export function placementStreamURL() {
  return websocketURL("/api/placement/stream");
}

export function placementAlertsStreamURL() {
  return websocketURL("/api/placement/alerts/stream");
}

export function presenceStreamURL() {
  return websocketURL("/api/presence/stream");
}

export class ApiError extends Error {
  status: number;
  code?: string;

  constructor(status: number, message: string, code?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let response: Response;
  try {
    response = await fetch(`${apiBase}${path}`, {
      ...init,
      credentials: "include",
      headers: {
        "Content-Type": "application/json",
        ...(init?.headers ?? {}),
      },
    });
  } catch (err) {
    throw new ApiError(0, err instanceof Error ? err.message : "network error");
  }
  const body = await response.text();
  let data: any = undefined;
  if (body) {
    try {
      data = JSON.parse(body);
    } catch {
      throw new ApiError(response.status || 0, response.statusText || "non-JSON response");
    }
  }
  if (!response.ok) {
    const message = data?.error?.message || response.statusText;
    throw new ApiError(response.status, message, data?.error?.code);
  }
  return data as T;
}

export async function requestBlob(path: string, init?: RequestInit): Promise<Blob> {
  let response: Response;
  try {
    response = await fetch(`${apiBase}${path}`, {
      ...init,
      credentials: "include",
      headers: { "Content-Type": "application/json", ...(init?.headers ?? {}) },
    });
  } catch (err) {
    throw new ApiError(0, err instanceof Error ? err.message : "network error");
  }
  if (response.ok) return response.blob();
  let data: any = undefined;
  try {
    data = JSON.parse(await response.text());
  } catch {
    throw new ApiError(response.status || 0, response.statusText || "non-JSON response");
  }
  throw new ApiError(response.status, data?.error?.message || response.statusText, data?.error?.code);
}

// Если backend ответил своим конвертом ошибки, он жив и интерфейс исправен:
// это доменная проблема одного запроса (недоступный executor, отвалившийся
// приёмник, упавший обработчик) и ей место в тосте. Гасим страницу только
// когда ответа нет вовсе или отвечает прокси без нашего конверта: сеть легла,
// backend не поднялся, nginx отдал свою 502/504.
export function isBackendOutage(err: unknown): boolean {
  if (!(err instanceof ApiError)) return false;
  if (err.status === 0) return true;
  if (err.code) return false;
  return err.status >= 500;
}

export function isUnauthorized(err: unknown): boolean {
  return err instanceof ApiError && err.status === 401;
}

export function keepFatal<T>(fallback: T): (err: unknown) => T {
  return (err: unknown) => {
    if (isUnauthorized(err) || isBackendOutage(err)) {
      throw err;
    }
    return fallback;
  };
}
