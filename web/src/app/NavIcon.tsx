import type { ReactNode } from "react";

/** The pages of the main navigation (KIN-157); each has one icon. */
export type NavPage =
  | "overview" | "projects" | "board" | "tasks" | "blockers" | "approvals" | "alerts"
  | "servers" | "runners" | "ghRunners" | "agents" | "network" | "storage"
  | "users" | "integrations" | "telegram" | "maintenance" | "audit" | "account" | "security";

const PATHS: Record<NavPage, ReactNode> = {
  overview: (
    <>
      <rect x="3.5" y="3.5" width="7" height="7" rx="1.5" />
      <rect x="13.5" y="3.5" width="7" height="7" rx="1.5" />
      <rect x="3.5" y="13.5" width="7" height="7" rx="1.5" />
      <rect x="13.5" y="13.5" width="7" height="7" rx="1.5" />
    </>
  ),
  projects: <path d="M3.5 7.5a2 2 0 0 1 2-2h3.8l2 2h7.2a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2Z" />,
  // KIN-245: three kanban columns with cards
  board: (
    <>
      <rect x="3.5" y="4" width="17" height="16" rx="2" />
      <path d="M9.5 4v16M14.5 4v16M5.8 7.5h1.5M11.2 7.5h1.6M11.2 10.5h1.6M16.7 7.5h1.5" />
    </>
  ),
  tasks: <path d="m4 6.5 1.5 1.5L8 5.5M4 12.5 5.5 14 8 11.5M4 18.5 5.5 20 8 17.5M11 7h9M11 13h9M11 19h9" />,
  // KIN-247: a queue of work with the first item held
  blockers: (
    <>
      <circle cx="7" cy="7" r="3.5" />
      <path d="M4.6 9.4 9.4 4.6M14 7h6.5M4 14.5h16.5M4 19.5h16.5" />
    </>
  ),
  approvals: (
    <>
      <path d="M12 3.5 5 6.2v5.6c0 4.2 2.9 7.4 7 8.7 4.1-1.3 7-4.5 7-8.7V6.2Z" />
      <path d="m9 12 2.2 2.2L15.5 10" />
    </>
  ),
  alerts: <path d="M6.5 16.5v-5a5.5 5.5 0 0 1 11 0v5l1.5 2h-14ZM10 21h4" />,
  // KIN-218: a server box with a status light and a link to the network below
  servers: (
    <>
      <rect x="4" y="3.5" width="16" height="12" rx="2" />
      <path d="M8 8h.01M11.5 8H16M8 11.5h8M12 15.5v3M6 20.5h12" />
    </>
  ),
  runners: (
    <>
      <rect x="3.5" y="4" width="17" height="7" rx="2" />
      <rect x="3.5" y="13" width="17" height="7" rx="2" />
      <path d="M7.5 7.5h.01M7.5 16.5h.01M11 7.5h5M11 16.5h5" />
    </>
  ),
  // KIN-219: GitHub Actions runners — a play triangle (a workflow run) inside a container.
  ghRunners: (
    <>
      <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" />
      <path d="m10 9 5 3-5 3Z" />
    </>
  ),
  agents: (
    <>
      <rect x="4.5" y="8" width="15" height="11.5" rx="3" />
      <path d="M12 4.5V8M9.5 13h.01M14.5 13h.01M9.5 16.5h5M2.5 12.5v3M21.5 12.5v3" />
    </>
  ),
  network: (
    <>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M3.5 12h17M12 3.5c2.3 2.4 3.4 5.2 3.4 8.5s-1.1 6.1-3.4 8.5c-2.3-2.4-3.4-5.2-3.4-8.5s1.1-6.1 3.4-8.5Z" />
    </>
  ),
  storage: (
    <>
      <ellipse cx="12" cy="6" rx="7.5" ry="2.75" />
      <path d="M4.5 6v12c0 1.5 3.4 2.75 7.5 2.75s7.5-1.25 7.5-2.75V6M4.5 12c0 1.5 3.4 2.75 7.5 2.75s7.5-1.25 7.5-2.75" />
    </>
  ),
  users: (
    <>
      <circle cx="9" cy="8" r="3.5" />
      <path d="M2.5 20a6.5 6.5 0 0 1 13 0M15.5 4.7a3.5 3.5 0 0 1 0 6.6M17.5 14.3a6.5 6.5 0 0 1 4 5.7" />
    </>
  ),
  integrations: <path d="M9 3.5V8M15 3.5V8M6.5 8h11v3a5.5 5.5 0 0 1-11 0ZM12 16.5v4" />,
  telegram: <path d="M20.5 4 3.5 10.8l5.8 2.1L17 7.5l-5.6 6.6.3 6 3-4 3.6 2.5Z" />,
  maintenance: (
    <path d="M14.5 6.2a4 4 0 0 0-5.2 5.2L3.8 17a1.6 1.6 0 0 0 2.2 2.2l5.6-5.5a4 4 0 0 0 5.2-5.2l-2.4 2.4-2.1-.4-.4-2.1Z" />
  ),
  audit: (
    <>
      <rect x="5" y="4.5" width="14" height="16" rx="2" />
      <path d="M9 3.5h6v2.5H9ZM8.5 11h7M8.5 14.5h7M8.5 18h4" />
    </>
  ),
  account: (
    <>
      <circle cx="12" cy="8.5" r="4" />
      <path d="M4.5 20.5a7.5 7.5 0 0 1 15 0" />
    </>
  ),
  security: <path d="M12 3.5 5 6v5.5c0 4.2 2.9 7.6 7 9 4.1-1.4 7-4.8 7-9V6Zm-3 8.5 2.2 2.2L15.5 10" />,
};

/** A page's icon: decorative (the link text names the page), drawn in the text colour. */
export function NavIcon({ page }: { page: NavPage }) {
  return (
    <svg className="nav-icon" aria-hidden="true" focusable="false" viewBox="0 0 24 24" fill="none" stroke="currentColor"
      strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round">
      {PATHS[page]}
    </svg>
  );
}
