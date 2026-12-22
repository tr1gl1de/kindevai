/**
 * KIN-598: how the build names and groups chunks to keep the first visit small. A small module in a file of its own
 * costs glue (imports and exports) and an entry in the lists of chunks to preload, which are part of the first load.
 */

interface Group {
  name: string;
  /** Paths under web/src. */
  modules: string[];
}

export const FIRST_LOAD_GROUPS: Group[] = [
  {
    // What the entry imports statically (sign-in and the shell): every first visit loads it, so one file serves it.
    name: "shell",
    modules: [
      "app/ChunkErrorBoundary.tsx",
      "app/ProjectTree.tsx",
      "app/Search.tsx",
      "app/SetupReminder.tsx",
      "app/UserMenu.tsx",
      "app/page.tsx",
      "features/demo/DemoBadge.tsx",
      "features/demo/api.ts",
      "features/demo/build.ts",
      "features/identity/AuthLayout.tsx",
      "features/identity/signInError.ts",
      "features/identity/webauthn.ts",
      "features/maintenance/MaintenanceBanner.tsx",
      "features/maintenance/api.ts",
      "features/projects/queries.ts",
      "features/tasks/queries.ts",
      "features/telegram/TelegramContext.tsx",
      "features/telegram/TelegramLoginButton.tsx",
      "features/telegram/queries.ts",
      "features/telegram/webapp.ts",
      "features/workbench/flag.ts",
      "i18n/LanguageSwitcher.tsx",
      "i18n/index.ts",
      "ui/Comb.tsx",
      "ui/theme.ts",
    ],
  },
  {
    // What only the Overview adds: apart from "shell", so the sign-in page does not load it.
    name: "home",
    modules: [
      "features/dashboard/api.ts",
      "features/dashboard/format.ts",
      "features/dashboard/waiting.ts",
      "features/ghRunners/model.ts",
      "features/ghRunners/queries.ts",
      "features/inbox/order.ts",
      "features/queues/api.ts",
      "features/queues/model.ts",
      "features/runners/OutputStorageSummary.tsx",
      "features/runners/StorageMeter.tsx",
      "features/runners/queries.ts",
      "features/runners/usage.ts",
      "features/setup/guide.ts",
    ],
  },
];

/** Matches the module ids of exactly these files. */
export const groupTest = (modules: string[]) => new RegExp(`/src/(${modules.map((m) => m.replaceAll(".", "\\.")).join("|")})$`);

/**
 * A lazy page or dialog keeps its name (easier to find in the browser and in a test); a shared chunk gets its hash
 * only, as its name is repeated in every list of chunks to preload.
 */
export const chunkFileNames = ({ isDynamicEntry }: { isDynamicEntry: boolean }) => (isDynamicEntry ? "assets/[name]-[hash].js" : "assets/[hash].js");
