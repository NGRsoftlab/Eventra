const initialRetryDelayMs = 1000;
const maxRetryDelayMs = 30000;

export interface LiveFeedHandlers {
  onMessage: (data: string) => void;
  onOpen?: () => void;
  onDown?: () => void;
}

export interface LiveFeed {
  close: () => void;
}

export function openLiveFeed(url: string, handlers: LiveFeedHandlers): LiveFeed {
  let socket: WebSocket | undefined;
  let retryTimer: number | undefined;
  let attempt = 0;
  let closed = false;

  function scheduleRetry() {
    if (closed || retryTimer !== undefined) return;
    const delay = Math.min(maxRetryDelayMs, initialRetryDelayMs * 2 ** Math.min(attempt, 5));
    attempt += 1;
    retryTimer = window.setTimeout(() => {
      retryTimer = undefined;
      connect();
    }, delay);
  }

  function connect() {
    if (closed) return;
    let next: WebSocket;
    try {
      next = new WebSocket(url);
    } catch {
      handlers.onDown?.();
      scheduleRetry();
      return;
    }
    socket = next;
    next.onopen = () => {
      attempt = 0;
      handlers.onOpen?.();
    };
    next.onmessage = (event) => {
      if (typeof event.data === "string") handlers.onMessage(event.data);
    };
    next.onclose = () => {
      if (socket === next) socket = undefined;
      handlers.onDown?.();
      scheduleRetry();
    };
    next.onerror = () => {
      handlers.onDown?.();
    };
  }

  connect();

  return {
    close() {
      closed = true;
      if (retryTimer !== undefined) {
        window.clearTimeout(retryTimer);
        retryTimer = undefined;
      }
      const current = socket;
      socket = undefined;
      if (!current) return;
      current.onopen = null;
      current.onmessage = null;
      current.onclose = null;
      current.onerror = null;
      current.close();
    },
  };
}
