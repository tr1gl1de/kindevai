/**
 * The layers of the interface (KIN-331, RFC KIN-A-35 "Атомарная сборка интерфейса"): tokens → atoms → molecules →
 * organisms → screens (features/, app/; the development gallery, gallery/, is one too). A module may use its own layer and the ones below it. Helpers (hooks, formats,
 * texts) draw nothing, so any layer may use them. Every module of web/src/ui is listed here once; layers.test.ts checks it.
 */
export const LAYERS = {
  /** One element with its states; knows nothing of what surrounds it. */
  atom: [
    "Avatar",
    "Badge",
    "BrandLogo",
    "Button",
    "Card",
    "Choice",
    "CliText",
    "ExternalLink",
    "Icon",
    "Input",
    "Kibi",
    "Progress",
    "RelativeTime",
    "Skeleton",
    "Spinner",
  ],
  /** A few atoms that do one job together: a labelled field, a meter with its figure. */
  molecule: [
    "Command",
    "CopyButton",
    "DescriptionList",
    "Field",
    "Intro",
    "Menu",
    "Meter",
    "Segmented",
    "Tabs",
    "Toolbar",
    "feedback",
    "notify",
  ],
  /** A part of a screen with its own behaviour: a list, a dialog, a chart. */
  organism: [
    "AuthHero",
    "ConfirmDialog",
    "ContextPanelSlot",
    "DataList",
    "DataTable",
    "Dialog",
    "FilterBar",
    "FormDialog",
    "FormFooter",
    "PageHeader",
    "unsaved",
    "chart/ChartFrame",
    "chart/ColumnChart",
    "chart/LineChart",
  ],
} as const;

export const HELPERS = [
  "coreErrors",
  "errors",
  "form",
  "format",
  "intl",
  "labels",
  "theme",
  "useFirstLoad",
  "useHighlightNew",
  "useMediaQuery",
  "useTabRow",
  "useUrlParams",
  "motion/PageMotion",
  "motion/motion",
  "motion/useEnterMotion",
  "motion/useListMotion",
] as const;

/**
 * Controls written by hand where an atom exists, per folder: a ratchet. A folder may only go down; lower its numbers when
 * you move it to the atoms, and delete its line at zero. Order: <button>, checkbox or radio, <select>, <progress>,
 * spinner, badge.
 */
export const RAW_ALLOWED: Record<string, readonly [number, number, number, number, number, number]> = {
  app: [6, 0, 1, 0, 0, 0],
  "features/agents": [0, 0, 0, 0, 0, 1],
  "features/alerts": [0, 3, 2, 0, 0, 1],
  "features/approvals": [2, 0, 0, 0, 0, 2],
  "features/artifacts": [1, 1, 2, 0, 1, 0],
  "features/autonomy": [0, 3, 0, 0, 0, 0],
  "features/cardAttachments": [1, 0, 0, 1, 0, 0],
  "features/ghRunners": [0, 13, 0, 0, 0, 0],
  "features/identity": [12, 2, 0, 0, 0, 0],
  "features/integrations": [0, 4, 0, 0, 0, 0],
  "features/maintenance": [2, 0, 0, 0, 0, 0],
  "features/network": [0, 2, 0, 0, 0, 0],
  "features/planDiscussion": [3, 0, 0, 1, 0, 2],
  "features/projects": [4, 0, 0, 0, 0, 1],
  "features/runners": [1, 6, 0, 0, 2, 0],
  "features/servers": [0, 2, 0, 0, 0, 0],
  "features/setup": [2, 0, 0, 0, 1, 0],
  "features/tasks": [0, 0, 0, 0, 0, 4],
  "features/telegram": [9, 0, 0, 0, 0, 0],
  "features/tracker": [1, 3, 0, 0, 0, 0],
  i18n: [0, 0, 1, 0, 0, 0],
};
