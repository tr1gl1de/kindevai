// KIN-352: every icon of the interface, named by what it means: one meaning = one icon (Nielsen 4, consistency). The
// shapes are Lucide's (ISC, web/public/third-party-licenses.txt), each imported from its own file, so a page loads only
// what it shows. A new icon is added here and shows up in the gallery (`make gallery`); icons.test.ts refuses one shape
// for two meanings and any shape drawn by hand. Why Lucide: KB KIN-A-35, section 31.

// Places: the menu, Settings, the account. The address of a page decides its icon (app/NavIcon.tsx placeIcon)
export { default as overviewIcon } from "lucide/dist/esm/icons/layout-dashboard.mjs";
export { default as inboxIcon } from "lucide/dist/esm/icons/inbox.mjs";
export { default as boardIcon } from "lucide/dist/esm/icons/square-kanban.mjs";
export { default as tasksIcon } from "lucide/dist/esm/icons/list-checks.mjs";
export { default as projectsIcon } from "lucide/dist/esm/icons/folder.mjs";
export { default as machinesIcon } from "lucide/dist/esm/icons/server.mjs";
export { default as ghRunnersIcon } from "lucide/dist/esm/icons/workflow.mjs";
export { default as agentIcon } from "lucide/dist/esm/icons/bot.mjs";
export { default as settingsIcon } from "lucide/dist/esm/icons/settings.mjs";
export { default as setupIcon } from "lucide/dist/esm/icons/flag.mjs";
export { default as integrationsIcon } from "lucide/dist/esm/icons/plug.mjs";
export { default as telegramIcon } from "lucide/dist/esm/icons/send.mjs";
export { default as usersIcon } from "lucide/dist/esm/icons/users.mjs";
export { default as networkIcon } from "lucide/dist/esm/icons/globe.mjs";
export { default as storageIcon } from "lucide/dist/esm/icons/database.mjs";
export { default as maintenanceIcon } from "lucide/dist/esm/icons/wrench.mjs";
export { default as auditIcon } from "lucide/dist/esm/icons/clipboard-list.mjs";
export { default as notificationsIcon } from "lucide/dist/esm/icons/bell.mjs";
export { default as securityIcon } from "lucide/dist/esm/icons/shield-check.mjs";

// Parts of a place: the tabs of a project, a machine, a task and "Waiting for you"
export { default as queuesIcon } from "lucide/dist/esm/icons/hourglass.mjs";
export { default as decisionsIcon } from "lucide/dist/esm/icons/stamp.mjs";
export { default as blockedIcon } from "lucide/dist/esm/icons/construction.mjs";
export { default as repositoriesIcon } from "lucide/dist/esm/icons/book-bookmark.mjs";
export { default as trackerIcon } from "lucide/dist/esm/icons/ticket.mjs";
export { default as autonomyIcon } from "lucide/dist/esm/icons/sliders-horizontal.mjs";
export { default as riskPolicyIcon } from "lucide/dist/esm/icons/scale.mjs";
export { default as activityIcon } from "lucide/dist/esm/icons/activity.mjs";
export { default as limitsIcon } from "lucide/dist/esm/icons/gauge.mjs";
export { default as accessIcon } from "lucide/dist/esm/icons/key-round.mjs";
export { default as planIcon } from "lucide/dist/esm/icons/map.mjs";
export { default as stepsIcon } from "lucide/dist/esm/icons/list-tree.mjs";

// Actions
export { default as searchIcon } from "lucide/dist/esm/icons/search.mjs";
export { default as filterIcon } from "lucide/dist/esm/icons/list-filter.mjs";
export { default as addIcon } from "lucide/dist/esm/icons/plus.mjs";
export { default as deleteIcon } from "lucide/dist/esm/icons/trash.mjs";
export { default as copyIcon } from "lucide/dist/esm/icons/copy.mjs";
export { default as refreshIcon } from "lucide/dist/esm/icons/refresh-cw.mjs";
export { default as moveUpIcon } from "lucide/dist/esm/icons/arrow-up.mjs";
export { default as moveDownIcon } from "lucide/dist/esm/icons/arrow-down.mjs";
export { default as dragIcon } from "lucide/dist/esm/icons/grip-vertical.mjs";
export { default as moreIcon } from "lucide/dist/esm/icons/ellipsis.mjs";
export { default as signOutIcon } from "lucide/dist/esm/icons/log-out.mjs";
export { default as sidePanelIcon } from "lucide/dist/esm/icons/panel-right.mjs";
export { default as otherSiteIcon } from "lucide/dist/esm/icons/external-link.mjs";
export { default as openIcon } from "lucide/dist/esm/icons/chevron-down.mjs";
export { default as closedIcon } from "lucide/dist/esm/icons/chevron-right.mjs";

// States
export { default as doneIcon } from "lucide/dist/esm/icons/check.mjs";
export { default as infoIcon } from "lucide/dist/esm/icons/info.mjs";
export { default as successIcon } from "lucide/dist/esm/icons/circle-check.mjs";
export { default as warningIcon } from "lucide/dist/esm/icons/triangle-exclamation-point.mjs";
export { default as errorIcon } from "lucide/dist/esm/icons/circle-x.mjs";
export { default as priorityCriticalIcon } from "lucide/dist/esm/icons/chevrons-up.mjs";
export { default as priorityHighIcon } from "lucide/dist/esm/icons/chevron-up.mjs";
export { default as priorityLowIcon } from "lucide/dist/esm/icons/chevrons-down.mjs";

// Things
export { default as passkeyIcon } from "lucide/dist/esm/icons/user-round-key.mjs";
export { default as computerIcon } from "lucide/dist/esm/icons/monitor.mjs";
export { default as phoneIcon } from "lucide/dist/esm/icons/smartphone.mjs";
export { default as fileIcon } from "lucide/dist/esm/icons/file.mjs";
export { default as textFileIcon } from "lucide/dist/esm/icons/file-text.mjs";
export { default as imageFileIcon } from "lucide/dist/esm/icons/file-image.mjs";
export { default as tableFileIcon } from "lucide/dist/esm/icons/file-spreadsheet.mjs";
export { default as archiveFileIcon } from "lucide/dist/esm/icons/file-archive.mjs";
