import type { GitHubApp } from "../../api/types";

/**
 * The page on GitHub where the App's permissions are changed. An App made by Kindevai is private, so the one account it is
 * installed on owns it; with several accounts the owner is not known, and the answer is undefined.
 */
export function appPermissionsURL(app: GitHubApp): string | undefined {
  const [only, ...others] = app.installations ?? [];
  if (!app.slug || !only?.url || others.length) return undefined;
  const at = /^(https:\/\/[^/]+(?:\/organizations\/[^/]+)?\/settings)\/installations\/\d+$/.exec(only.url);
  return at ? `${at[1]}/apps/${encodeURIComponent(app.slug)}/permissions` : undefined;
}
