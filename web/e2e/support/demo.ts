// The demo dataset (KIN-154, cmd/ai-platform/demoseed.go) as the suite sees it.

export const DEMO_LOGIN = "demo";
export const DEMO_PASSWORD = "kindevai-demo";

/** The seed's pinned "now" (`demo --now`, Go demoEpoch): the browser clock stands still here, so relative times never move. */
export const DEMO_NOW = "2026-12-01T09:00:00Z";

export interface Ids {
  project: string;
  /** A task with a plan discussion (chat) and an attachment. */
  chatTask: string;
  /** A task that stopped on CI and waits for a person. */
  blockedTask: string;
  /** A task whose agent works now, and one that is done (KIN-563). */
  runningTask: string;
  doneTask: string;
  /** The pending request to run chatTask's plan. */
  approval: string;
  /** KIN-370: a merge into dev that can be decided now. */
  mergeApproval: string;
  /** KIN-583: the task of that merge: its page shows the review card. */
  mergeTask: string;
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

export function findIds(data: { projects: unknown; tasks: unknown; runners: unknown; approvals: unknown }): Ids {
  const projects = data.projects as (Named & { name: string })[];
  const tasks = (data.tasks as { tasks: (Named & { title: string })[] }).tasks;
  const runners = data.runners as (Named & { hostname: string })[];
  const approvals = data.approvals as (Named & { taskId: string; taskTitle: string; scope: string })[];
  return {
    project: pick(projects, "project Acme Payments", (p) => p.name === "Acme Payments"),
    chatTask: pick(tasks, "task with a plan discussion", (t) => t.title === "Encrypt card fingerprints at rest"),
    blockedTask: pick(tasks, "task stopped on CI", (t) => t.title === "Settle payouts in the merchant's currency"),
    runningTask: pick(tasks, "task with a working agent", (t) => t.title === "Add Apple Pay to checkout"),
    doneTask: pick(tasks, "finished task", (t) => t.title === "Save cards for returning customers"),
    approval: pick(approvals, "plan waiting for approval", (a) => a.taskTitle === "Encrypt card fingerprints at rest" && a.scope === "execute"),
    mergeApproval: pick(approvals, "merge waiting for approval", (a) => a.taskTitle === "Biometric sign-in on Android" && a.scope === "integrate_dev"),
    mergeTask: approvals.find((a) => a.taskTitle === "Biometric sign-in on Android" && a.scope === "integrate_dev")!.taskId,
    runner: pick(runners, "runner build-01", (r) => r.hostname === "build-01"),
  };
}

/** How far from the wall clock a timestamp counts as written live by the running demo (not by the seed). */
const LIVE_WINDOW_MS = 6 * 60 * 60 * 1000;
const ISO = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/;
const MINUTE = 60_000;
/** The most one running period counts (domain.MaxWorkPeriod), and how long the seeded running step has worked (demoNextStepFor). */
const WORK_CAP = 24 * 60 * MINUTE;
const RUNNING_FOR = 14 * MINUTE;
const GiB = 1024 ** 3;

/** A fixed Control Plane data volume: 512 GiB, 25% used. */
export const CP_DISK = {
  mountOrVolumeId: "/",
  path: "/var/lib/kindevai",
  totalBytes: 512 * GiB,
  availableBytes: 384 * GiB,
  freeBytes: 384 * GiB,
  usedPercent: 25,
  level: "ok",
};
const CP_USED = CP_DISK.totalBytes - CP_DISK.availableBytes;

/**
 * Live values in API responses, rewritten to read as of the seed's "now" (where the browser clock stands still):
 * - timestamps within a few hours of the wall clock and after the demo's "now" (the seeded online runners heartbeat
 *   at wall-clock time) become the demo's "now"; the seed's own timestamps, future ones included, stay;
 * - future times of such a live record (the CLI limits' resets the demo refreshes) keep their distance from it;
 * - durations the server runs up to the wall clock (calendar time of a running task, agent time of a running CLI)
 *   lose the time since the demo's "now", rounded to the minute;
 * - the Control Plane's own disk (the data directory of whatever machine runs the suite) reads as CP_DISK, in its
 *   volumes and in the samples of its history chart;
 * - a disk's history is one point at the demo's "now", without a forecast: the running demo adds a point at every full
 *   hour, and a run that passed one showed a chart on the screens after it (KIN-307).
 */
export function pinLiveValues(json: string, wallClock: number = Date.now()): string {
  const now = Date.parse(DEMO_NOW);
  const shift = (ms: number) => Math.max(0, Math.round((ms - (wallClock - now)) / MINUTE) * MINUTE);
  // A period at the cap no longer says when it began: each capped one reads as the seed's running step.
  const running = (ms: number) => {
    const capped = ms < wallClock - now ? Math.floor(ms / WORK_CAP) : 0; // longer than since "now": a real period
    return capped > 0 ? ms - capped * (WORK_CAP - RUNNING_FOR) : shift(ms);
  };
  const isLive = (t: number) => t > now && Math.abs(t - wallClock) <= LIVE_WINDOW_MS;
  // anchor: when the enclosing record was written live (its latest live, not future, timestamp), if any.
  const walk = (v: unknown, anchor?: number): unknown => {
    if (typeof v === "string" && ISO.test(v)) {
      const t = Date.parse(v);
      // A future time of a live record (a CLI limit's reset) keeps its distance from the record.
      if (anchor !== undefined && t > wallClock) return new Date(now + (t - anchor)).toISOString();
      return isLive(t) ? DEMO_NOW : v;
    }
    if (Array.isArray(v)) return v.map((x) => walk(x, anchor));
    if (v !== null && typeof v === "object") {
      const own = Object.values(v)
        .filter((x): x is string => typeof x === "string" && ISO.test(x))
        .map((x) => Date.parse(x))
        .filter((t) => isLive(t) && t <= wallClock);
      const here = own.length > 0 ? Math.max(...own) : anchor;
      const o = Object.fromEntries(Object.entries(v).map(([k, x]) => [k, walk(x, here)]));
      if (o.running === true && typeof o.calendarMs === "number") o.calendarMs = shift(o.calendarMs);
      if (o.agentStatus === "running" && typeof o.agentMs === "number") o.agentMs = running(o.agentMs);
      if (o.status === "running" && typeof o.ms === "number") o.ms = running(o.ms);
      if (o.workStatus === "running" && typeof o.workMs === "number") o.workMs = running(o.workMs);
      if (o.kind === "control_plane" && Array.isArray(o.volumes)) {
        o.volumes = o.volumes.map((vol) => (vol !== null && typeof vol === "object" ? { ...vol, ...CP_DISK } : vol));
      }
      for (const [key, windowDays] of [["forecast7d", 7], ["forecast30d", 30]] as const) {
        if (key in o) o[key] = { state: "insufficient_data", windowDays, growthBytesPerDay: 0, daysTo85: null, daysTo90: null };
      }
      if (typeof o.kind === "string" && o.history !== null && typeof o.history === "object") {
        const last = (xs: unknown) => (Array.isArray(xs) ? xs.slice(-1).map((x: object) => ({ ...x, at: DEMO_NOW })) : xs);
        o.history = Object.fromEntries(Object.entries(o.history).map(([role, xs]) => [role, last(xs)]));
      }
      // KIN-189: and the points of its history chart (machine detail), which plot the same host disk.
      if (o.kind === "control_plane" && o.history !== null && typeof o.history === "object") {
        const pin = (x: unknown) =>
          x !== null && typeof x === "object" ? { ...x, totalBytes: CP_DISK.totalBytes, usedBytes: CP_USED } : x;
        o.history = Object.fromEntries(
          Object.entries(o.history).map(([role, xs]) => [role, Array.isArray(xs) ? xs.map(pin) : xs]),
        );
      }
      return o;
    }
    return v;
  };
  let body: unknown;
  try {
    body = JSON.parse(json);
  } catch {
    return json; // not JSON after all (e.g. an empty body): nothing to pin
  }
  return JSON.stringify(walk(body));
}
