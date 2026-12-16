// Module-scope cache: the page component is destroyed when the user navigates
// away, so anything that must outlive that lives here for the browser session.
// Values are kept as-is (File handles included) and never serialised.

const cache = new Map<string, unknown>();

export function readCache<T>(key: string): T | undefined {
  return cache.get(key) as T | undefined;
}

export function writeCache(key: string, value: unknown) {
  cache.set(key, value);
}

export function dropCache(key: string) {
  cache.delete(key);
}

// Snapshot rather than the live iterator, so a caller can write to the cache
// while walking it.
export function cacheEntries<T>(): Array<[string, T]> {
  return [...cache.entries()] as Array<[string, T]>;
}
