/**
 * The main menu (KIN-271): nine items, and which of them each address belongs to. A new page registers here: a first
 * path segment in OWNER (navigation.test.tsx asks for it). A page without an item of its own is a tab (SectionTabs.tsx)
 * or a section of Settings (features/settings/sections.tsx).
 */
export type NavPage = "overview" | "inbox" | "board" | "tasks" | "projects" | "machines" | "ghRunners" | "agents" | "settings";

export const navPath: Record<NavPage, string> = {
  overview: "/",
  inbox: "/approvals", // until KIN-274 gives it a page of its own
  board: "/board",
  tasks: "/tasks",
  projects: "/projects",
  machines: "/machines",
  ghRunners: "/github-runners",
  agents: "/agents",
  settings: "/settings",
};

export interface NavSection {
  label: "nav.groupWork" | "nav.groupInfrastructure" | "nav.groupSystem";
  pages: NavPage[];
}

const work: NavSection = { label: "nav.groupWork", pages: ["overview", "inbox", "board", "tasks", "projects"] };

export const navSections = (owner: boolean): NavSection[] =>
  owner
    ? [
        work,
        { label: "nav.groupInfrastructure", pages: ["machines", "ghRunners", "agents"] },
        { label: "nav.groupSystem", pages: ["settings"] },
      ]
    : [work];

const OWNER: Record<string, NavPage> = {
  "": "overview",
  approvals: "inbox",
  blockers: "inbox",
  queues: "inbox",
  alerts: "inbox",
  board: "board",
  issues: "board",
  tasks: "tasks",
  projects: "projects",
  machines: "machines",
  servers: "machines", // the addresses before KIN-275 lead to /machines
  runners: "machines",
  "github-runners": "ghRunners",
  agents: "agents",
  settings: "settings",
  setup: "settings",
  integrations: "settings",
  users: "settings",
  network: "settings",
  infrastructure: "settings",
  audit: "settings",
};

/** The menu item a page belongs to; undefined for the account pages and unknown addresses. */
export function navPageOf(pathname: string): NavPage | undefined {
  if (/^\/projects\/[^/]+\/board$/.test(pathname)) return "board";
  const segment = pathname.split("/")[1] ?? "";
  return Object.hasOwn(OWNER, segment) ? OWNER[segment] : undefined;
}
