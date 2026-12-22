/** The part of a project's Tracker tab where its YouTrack is set up (KIN-589): the one place other screens lead to. */
export const YOUTRACK_ANCHOR = "youtrack";
export const youtrackPlace = (projectId: string) => `/projects/${encodeURIComponent(projectId)}/tracker#${YOUTRACK_ANCHOR}`;
