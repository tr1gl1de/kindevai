// KIN-555: loads the Mini App's client chunk (theme, safe areas, events) for a Telegram launch, surviving a failed fetch.

const RELOADED_KEY = "kindevai.tg-client-reloaded";

type Client = typeof import("./client");

/**
 * The chunk, or null when it will not load (the app then renders with the default theme). A failed fetch is tried once
 * more; if that fails too, the page reloads once (a deploy may have replaced the chunk's hash), guarded by a session
 * flag so it cannot loop. The returned promise never settles while the reload is under way.
 */
export async function loadClient(
  load: () => Promise<Client> = () => import("./client"),
  reload: () => void = () => window.location.reload(),
  store: Storage | null = safeSession(),
): Promise<Client | null> {
  for (let attempt = 0; attempt < 2; attempt++) {
    try {
      const client = await load();
      try {
        store?.removeItem(RELOADED_KEY);
      } catch {
        // storage blocked: nothing to clear
      }
      return client;
    } catch {
      // try again, then reload
    }
  }
  try {
    if (store && !store.getItem(RELOADED_KEY)) {
      store.setItem(RELOADED_KEY, "1");
      reload();
      return new Promise<never>(() => {});
    }
  } catch {
    // storage blocked: no safe way to guard a reload; fall through to the default theme
  }
  return null;
}

function safeSession(): Storage | null {
  try {
    return window.sessionStorage;
  } catch {
    return null;
  }
}
