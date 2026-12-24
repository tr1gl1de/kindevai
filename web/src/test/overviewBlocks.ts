/** KIN-643: the Overview's folded blocks, open as for a person who opened each of them once. */
export function openOverviewBlocks(...userIds: string[]) {
  for (const user of userIds) {
    for (const block of ["capacity", "metrics", "hours", "states", "integrations", "activity"]) {
      window.localStorage.setItem(`kindevai.section.overview.${block}.${user}`, "open");
    }
  }
}
