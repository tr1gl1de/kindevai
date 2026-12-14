import { Icon, type IconNode } from "../ui/Icon";
import {
  agentIcon, alertsIcon, boardIcon, ghRunnersIcon, inboxIcon, machinesIcon, moreIcon, overviewIcon, projectsIcon, securityIcon, settingsIcon, tasksIcon,
} from "../ui/icons";
import type { NavPage } from "./navigation";

/** One icon per menu item (KIN-157), the user menu's two and the tab bar's "More". */
const ICONS: Record<NavPage | "alerts" | "security" | "more", IconNode> = {
  overview: overviewIcon,
  inbox: inboxIcon,
  board: boardIcon,
  tasks: tasksIcon,
  projects: projectsIcon,
  machines: machinesIcon,
  ghRunners: ghRunnersIcon,
  agents: agentIcon,
  settings: settingsIcon,
  alerts: alertsIcon,
  security: securityIcon,
  more: moreIcon,
};

/** The text next to it names what it opens. */
export const NavIcon = ({ page }: { page: keyof typeof ICONS }) => <Icon of={ICONS[page]} className="nav-icon" />;
