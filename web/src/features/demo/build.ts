/** Whether this is a developer build (Vite dev server or test run), not a production bundle. A function so tests can mock it. */
export function devBuild(): boolean {
  return import.meta.env.DEV;
}
