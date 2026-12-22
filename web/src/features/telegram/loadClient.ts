// KIN-555: loads the Mini App's client chunk (theme, safe areas, events) for a Telegram launch, surviving a failed fetch.
import { loadWithReload, safeSession } from "../../ui/loadWithReload";

const RELOADED_KEY = "kindevai.tg-client-reloaded";

type Client = typeof import("./client");

/** The chunk, or null when it will not load after a retry and a reload (the app then renders with the default theme). */
export function loadClient(
  load: () => Promise<Client> = () => import("./client"),
  reload: () => void = () => window.location.reload(),
  store: Storage | null = safeSession(),
): Promise<Client | null> {
  return loadWithReload(load, RELOADED_KEY, reload, store).catch(() => null);
}
