/** Leaves the app for a page of the server (the GitHub hand-over page, KIN-280); a module of its own so tests replace it. */
export function leaveTo(path: string) {
  window.location.assign(path);
}

/** The GitHub part of the Integrations page. */
const GITHUB_SECTION = "/integrations#github-title";

const FROM_KEY = "kindevai.github-from";

/** Remembers which page started the trip to GitHub, so the way back ends there. */
export function rememberStart(path: string) {
  try {
    window.sessionStorage.setItem(FROM_KEY, path);
  } catch {
    // storage blocked: the way back ends on the Integrations page
  }
}

/** The page that started the trip: the setup guide or Integrations, nothing else. */
export function takeStart(): string {
  try {
    const from = window.sessionStorage.getItem(FROM_KEY);
    window.sessionStorage.removeItem(FROM_KEY);
    return from === "/setup" ? from : GITHUB_SECTION;
  } catch {
    return GITHUB_SECTION;
  }
}
