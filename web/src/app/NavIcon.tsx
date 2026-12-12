import type { ReactNode } from "react";
import type { NavPage } from "./navigation";

/** One icon per menu item (KIN-157), the user menu's two and the tab bar's "More". */
type IconName = NavPage | "alerts" | "security" | "more";

const PATHS: Record<IconName, ReactNode> = {
  overview: (
    <>
      <rect x="3.5" y="3.5" width="7" height="7" rx="1.5" />
      <rect x="13.5" y="3.5" width="7" height="7" rx="1.5" />
      <rect x="3.5" y="13.5" width="7" height="7" rx="1.5" />
      <rect x="13.5" y="13.5" width="7" height="7" rx="1.5" />
    </>
  ),
  projects: <path d="M3.5 7.5a2 2 0 0 1 2-2h3.8l2 2h7.2a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2Z" />,
  board: (
    <>
      <rect x="3.5" y="4" width="17" height="16" rx="2" />
      <path d="M9.5 4v16M14.5 4v16M5.8 7.5h1.5M11.2 7.5h1.6M11.2 10.5h1.6M16.7 7.5h1.5" />
    </>
  ),
  tasks: <path d="m4 6.5 1.5 1.5L8 5.5M4 12.5 5.5 14 8 11.5M4 18.5 5.5 20 8 17.5M11 7h9M11 13h9M11 19h9" />,
  machines: (
    <>
      <rect x="4" y="3.5" width="16" height="12" rx="2" />
      <path d="M8 8h.01M11.5 8H16M8 11.5h8M12 15.5v3M6 20.5h12" />
    </>
  ),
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
  alerts: <path d="M6.5 16.5v-5a5.5 5.5 0 0 1 11 0v5l1.5 2h-14ZM10 21h4" />,
  security: <path d="M12 3.5 5 6v5.5c0 4.2 2.9 7.6 7 9 4.1-1.4 7-4.8 7-9V6Zm-3 8.5 2.2 2.2L15.5 10" />,
  // KIN-271: a tray with something in it
  inbox: <path d="M3.5 13.5 6 5h12l2.5 8.5V18a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2ZM3.5 13.5H8a4 4 0 0 0 8 0h4.5" />,
  settings: (
    <>
      <path d="M4 7h9M18 7h2M4 17h2M11 17h9" />
      <circle cx="15.5" cy="7" r="2.5" />
      <circle cx="8.5" cy="17" r="2.5" />
    </>
  ),
  more: <path strokeWidth="3" d="M5.5 12h.01M12 12h.01M18.5 12h.01" />,
};

/** A decorative icon in the text colour: the text next to it names what it opens. */
export function Glyph({ children }: { children: ReactNode }) {
  return (
    <svg className="nav-icon" aria-hidden="true" focusable="false" viewBox="0 0 24 24" fill="none" stroke="currentColor"
      strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round">
      {children}
    </svg>
  );
}

export const NavIcon = ({ page }: { page: IconName }) => <Glyph>{PATHS[page]}</Glyph>;
