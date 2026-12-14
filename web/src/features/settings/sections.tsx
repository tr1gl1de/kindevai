import type { IconNode } from "../../ui/Icon";
import { auditIcon, integrationsIcon, maintenanceIcon, networkIcon, setupIcon, storageIcon, telegramIcon, usersIcon } from "../../ui/icons";

/**
 * The sections of Settings (KIN-271), in the order of their navigation. A section keeps its own address; to add one, put
 * it here, its name and hint in `settings.*`, and its route under SettingsLayout (app/App.tsx).
 */
export const sections = [
  {
    name: "setup",
    to: "/setup",
    icon: setupIcon,
  },
  {
    name: "integrations",
    to: "/integrations",
    icon: integrationsIcon,
  },
  {
    name: "telegram",
    to: "/settings/telegram",
    icon: telegramIcon,
  },
  {
    name: "users",
    to: "/users",
    icon: usersIcon,
  },
  {
    name: "network",
    to: "/network",
    icon: networkIcon,
  },
  {
    name: "storage",
    to: "/infrastructure/storage",
    icon: storageIcon,
  },
  {
    name: "maintenance",
    to: "/settings/maintenance",
    icon: maintenanceIcon,
  },
  {
    name: "audit",
    to: "/audit",
    icon: auditIcon,
  },
] as const satisfies { name: string; to: string; icon: IconNode }[];
