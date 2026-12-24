/** Text from the model, a task or the runner: cut to a bound and shown as text, never read as markup or a link. */
export const EXCERPT = 160;
export const clip = (s: string, max = EXCERPT) => (s.length > max ? `${s.slice(0, max).trimEnd()}…` : s);

/** The value of a closed map for an untrusted key: nothing for a key that is not its own (`__proto__`, a newer code). */
export const own = <K extends string>(map: Record<K, string>, key: string | undefined): K | undefined =>
  key !== undefined && Object.hasOwn(map, key) ? (key as K) : undefined;

/** A task's page. Only for ids the server itself named (KIN-582): never one read from the model's words. */
export const taskPath = (id: string) => `/tasks/${encodeURIComponent(id)}`;

/** An address from outside (a tracker task) as a link: http(s) only, without a user name in it; else nothing. */
export const safeUrl = (url: string | undefined): string | undefined => {
  try {
    const u = new URL(url ?? "");
    return (u.protocol === "https:" || u.protocol === "http:") && !u.username && !u.password ? u.href : undefined;
  } catch {
    return undefined;
  }
};
