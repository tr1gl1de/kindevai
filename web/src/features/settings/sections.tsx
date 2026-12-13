import type { ReactNode } from "react";

/**
 * The sections of Settings (KIN-271), in the order of their navigation. A section keeps its own address; to add one, put
 * it here, its name and hint in `settings.*`, and its route under SettingsLayout (app/App.tsx).
 */
export const sections = [
  {
    name: "setup",
    to: "/setup",
    icon: <path d="M5 20.5v-17M5 4.5h12.5l-2.5 4 2.5 4H5" />,
  },
  {
    name: "integrations",
    to: "/integrations",
    icon: <path d="M9 3.5V8M15 3.5V8M6.5 8h11v3a5.5 5.5 0 0 1-11 0ZM12 16.5v4" />,
  },
  {
    name: "telegram",
    to: "/settings/telegram",
    icon: <path d="M20.5 4 3.5 10.8l5.8 2.1L17 7.5l-5.6 6.6.3 6 3-4 3.6 2.5Z" />,
  },
  {
    name: "users",
    to: "/users",
    icon: (
      <>
        <circle cx="9" cy="8" r="3.5" />
        <path d="M2.5 20a6.5 6.5 0 0 1 13 0M15.5 4.7a3.5 3.5 0 0 1 0 6.6M17.5 14.3a6.5 6.5 0 0 1 4 5.7" />
      </>
    ),
  },
  {
    name: "network",
    to: "/network",
    icon: (
      <>
        <circle cx="12" cy="12" r="8.5" />
        <path d="M3.5 12h17M12 3.5c2.3 2.4 3.4 5.2 3.4 8.5s-1.1 6.1-3.4 8.5c-2.3-2.4-3.4-5.2-3.4-8.5s1.1-6.1 3.4-8.5Z" />
      </>
    ),
  },
  {
    name: "storage",
    to: "/infrastructure/storage",
    icon: (
      <>
        <ellipse cx="12" cy="6" rx="7.5" ry="2.75" />
        <path d="M4.5 6v12c0 1.5 3.4 2.75 7.5 2.75s7.5-1.25 7.5-2.75V6M4.5 12c0 1.5 3.4 2.75 7.5 2.75s7.5-1.25 7.5-2.75" />
      </>
    ),
  },
  {
    name: "maintenance",
    to: "/settings/maintenance",
    icon: (
      <path d="M14.5 6.2a4 4 0 0 0-5.2 5.2L3.8 17a1.6 1.6 0 0 0 2.2 2.2l5.6-5.5a4 4 0 0 0 5.2-5.2l-2.4 2.4-2.1-.4-.4-2.1Z" />
    ),
  },
  {
    name: "audit",
    to: "/audit",
    icon: (
      <>
        <rect x="5" y="4.5" width="14" height="16" rx="2" />
        <path d="M9 3.5h6v2.5H9ZM8.5 11h7M8.5 14.5h7M8.5 18h4" />
      </>
    ),
  },
] as const satisfies { name: string; to: string; icon: ReactNode }[];
