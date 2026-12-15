import { Icon, type IconNode } from "../ui/Icon";
import {
  agentIcon, boardIcon, ghRunnersIcon, inboxIcon, machinesIcon, moreIcon, notificationsIcon, overviewIcon, projectsIcon, securityIcon, settingsIcon, tasksIcon,
} from "../ui/icons";
import { navPageOf, type NavPage } from "./navigation";

/** One icon per menu item (KIN-157), the user menu's two and the tab bar's "More". */
const ICONS: Record<NavPage | "notifications" | "security" | "more", IconNode> = {
  overview: overviewIcon,
  inbox: inboxIcon,
  board: boardIcon,
  tasks: tasksIcon,
  projects: projectsIcon,
  machines: machinesIcon,
  ghRunners: ghRunnersIcon,
  agents: agentIcon,
  settings: settingsIcon,
  notifications: notificationsIcon,
  security: securityIcon,
  more: moreIcon,
};

/** The text next to it names what it opens. */
export const NavIcon = ({ page }: { page: keyof typeof ICONS }) => <Icon of={ICONS[page]} className="nav-icon" />;

/** The icon of the section an address belongs to. Settings adds its own sections (features/settings/SettingsLayout.tsx). */
export function placeIcon(pathname: string): IconNode | undefined {
  const page = navPageOf(pathname) ?? (/^\/account\/(security|notifications)$/.exec(pathname)?.[1] as "security" | "notifications" | undefined);
  return page === undefined ? undefined : ICONS[page];
}
