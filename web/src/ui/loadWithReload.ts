/**
 * Loads a chunk of the app (KIN-555, KIN-605), surviving a failed fetch: tried once more, then the page reloads once,
 * since a release may have replaced the chunk's hash; `key` is a session flag so it cannot loop. The promise never
 * settles while the reload is under way; it rejects when a reload did not help or must not happen.
 * A stylesheet that failed is not tried again: Vite counts it as seen, so the next import would succeed without it.
 */
export async function loadWithReload<T>(load: () => Promise<T>, key: string, reload: () => void, store: Storage | null, mayReload = () => true): Promise<T> {
  let failure: unknown;
  for (let attempt = 0; attempt < 2; attempt++) {
    try {
      const chunk = await load();
      try {
        store?.removeItem(key);
      } catch {
        // storage blocked: nothing to clear
      }
      return chunk;
    } catch (e) {
      failure = e;
      if (e instanceof Error && e.message.startsWith("Unable to preload CSS")) break;
    }
  }
  try {
    if (store && mayReload() && !store.getItem(key)) {
      store.setItem(key, "1");
      reload();
      return new Promise<never>(() => {});
    }
  } catch {
    // storage blocked: no safe way to guard a reload
  }
  throw failure;
}

export function safeSession(): Storage | null {
  try {
    return window.sessionStorage;
  } catch {
    return null;
  }
}
