// The demo dataset (KIN-154, cmd/ai-platform/demoseed.go) as the suite sees it.

export const DEMO_LOGIN = "demo";
export const DEMO_PASSWORD = "kindevai-demo";

/** The seed's fixed "now" (demoEpoch): the browser clock stands still here, so relative times never move. */
export const DEMO_NOW = "2026-12-01T09:00:00Z";

export interface Ids {
  project: string;
  /** A task with a plan discussion (chat) and an attachment. */
  chatTask: string;
  /** An approved runner that is online (kept online by the demo's own heartbeats). */
  runner: string;
}

interface Named {
  id: string;
}

function pick<T extends Named>(list: T[], what: string, ok: (x: T) => boolean): string {
  const hit = list.find(ok);
  if (!hit) throw new Error(`demo dataset: no ${what}; did the seed change? (cmd/ai-platform/demoseed.go)`);
  return hit.id;
}

export function findIds(data: { projects: unknown; tasks: unknown; runners: unknown }): Ids {
  const projects = data.projects as (Named & { name: string })[];
  const tasks = (data.tasks as { tasks: (Named & { title: string })[] }).tasks;
  const runners = data.runners as (Named & { hostname: string })[];
  return {
    project: pick(projects, "project Acme Payments", (p) => p.name === "Acme Payments"),
    chatTask: pick(tasks, "task with a plan discussion", (t) => t.title === "Encrypt card fingerprints at rest"),
    runner: pick(runners, "runner build-01", (r) => r.hostname === "build-01"),
  };
}

/** How far from the wall clock a timestamp counts as written live by the running demo (not by the seed). */
const LIVE_WINDOW_MS = 6 * 60 * 60 * 1000;

/**
 * Live values in API responses: the seeded online runners heartbeat at wall-clock time. Timestamps within a few hours
 * of the wall clock (and after the demo's "now") are pinned to the demo's "now", so the screens read as of the seed
 * and the frozen browser clock; the seed's own timestamps, future ones included, stay as they are.
 */
export function pinLiveTimestamps(json: string, wallClock: number = Date.now()): string {
  const now = Date.parse(DEMO_NOW);
  return json.replace(/"(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}))"/g, (m, iso: string) => {
    const t = Date.parse(iso);
    return t > now && Math.abs(t - wallClock) <= LIVE_WINDOW_MS ? `"${DEMO_NOW}"` : m;
  });
}
