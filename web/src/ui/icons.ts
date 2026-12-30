// KIN-352: every icon of the interface, named by what it means: one meaning = one icon (Nielsen 4, consistency). The
// shapes are Lucide's (ISC, web/public/third-party-licenses.txt), each imported from its own file, so a page loads only
// what it shows. A new icon is added here and shows up in the gallery (`make gallery`); icons.test.ts refuses one shape
// for two meanings and any shape drawn by hand outside ui/ownIcons.ts, where Lucide has none. Why Lucide: KB KIN-A-35, section 31.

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
export { default as relationsIcon } from "lucide/dist/esm/icons/waypoints.mjs";

// Sorting of a column, and which way a figure moved since the period it is compared with
export { default as sortNoneIcon } from "lucide/dist/esm/icons/chevrons-up-down.mjs";
export { default as sortAscendingIcon } from "lucide/dist/esm/icons/arrow-up-narrow-wide.mjs";
export { default as sortDescendingIcon } from "lucide/dist/esm/icons/arrow-down-wide-narrow.mjs";
export { default as trendUpIcon } from "lucide/dist/esm/icons/trending-up.mjs";
export { default as trendFlatIcon } from "lucide/dist/esm/icons/minus.mjs";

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

// For screens to come (KIN-372); what no page imports is not in the bundle.

// Code: the history, pull requests, files
export { default as branchIcon } from "lucide/dist/esm/icons/git-branch.mjs";
export { default as commitIcon } from "lucide/dist/esm/icons/git-commit-horizontal.mjs";
export { default as pullRequestIcon } from "lucide/dist/esm/icons/git-pull-request.mjs";
export { default as pullRequestDraftIcon } from "lucide/dist/esm/icons/git-pull-request-draft.mjs";
export { default as pullRequestClosedIcon } from "lucide/dist/esm/icons/git-pull-request-closed.mjs";
export { default as mergedIcon } from "lucide/dist/esm/icons/git-merge.mjs";
export { default as conflictIcon } from "lucide/dist/esm/icons/git-merge-conflict.mjs";
export { default as diffIcon } from "lucide/dist/esm/icons/file-diff.mjs";
export { default as folderOpenIcon } from "lucide/dist/esm/icons/folder-open.mjs";
export { default as codeFileIcon } from "lucide/dist/esm/icons/file-code.mjs";
export { default as configFileIcon } from "lucide/dist/esm/icons/file-cog.mjs";
export { default as attachmentIcon } from "lucide/dist/esm/icons/paperclip.mjs";

// Checks (passed and failed are successIcon and errorIcon)
export { default as ciQueuedIcon } from "lucide/dist/esm/icons/clock.mjs";
export { default as ciRunningIcon } from "lucide/dist/esm/icons/loader-circle.mjs";
export { default as ciCancelledIcon } from "lucide/dist/esm/icons/circle-slash.mjs";
export { default as ciSkippedIcon } from "lucide/dist/esm/icons/skip-forward.mjs";

// Machines (their states: ownIcons.ts)
export { default as machineOfflineIcon } from "lucide/dist/esm/icons/server-off.mjs";
export { default as cpuIcon } from "lucide/dist/esm/icons/cpu.mjs";
export { default as memoryIcon } from "lucide/dist/esm/icons/memory-stick.mjs";
export { default as ipAddressIcon } from "lucide/dist/esm/icons/ethernet-port.mjs";
export { default as noNetworkIcon } from "lucide/dist/esm/icons/wifi-off.mjs";

// Cards of a tracker
export { default as issueBacklogIcon } from "lucide/dist/esm/icons/circle-dashed.mjs";
export { default as issueOpenIcon } from "lucide/dist/esm/icons/circle.mjs";
export { default as issueInProgressIcon } from "lucide/dist/esm/icons/circle-dot.mjs";
export { default as issueReviewIcon } from "lucide/dist/esm/icons/eye.mjs";
export { default as priorityNormalIcon } from "lucide/dist/esm/icons/equal.mjs";

// The workspace: panels, tabs, input
export { default as terminalIcon } from "lucide/dist/esm/icons/square-terminal.mjs";
export { default as logIcon } from "lucide/dist/esm/icons/scroll-text.mjs";
export { default as leftPanelIcon } from "lucide/dist/esm/icons/panel-left.mjs";
export { default as bottomPanelIcon } from "lucide/dist/esm/icons/panel-bottom.mjs";
export { default as splitRightIcon } from "lucide/dist/esm/icons/columns-2.mjs";
export { default as splitDownIcon } from "lucide/dist/esm/icons/rows-2.mjs";
export { default as newTabIcon } from "lucide/dist/esm/icons/app-window.mjs";
export { default as pinIcon } from "lucide/dist/esm/icons/pin.mjs";
export { default as unpinIcon } from "lucide/dist/esm/icons/pin-off.mjs";
export { default as maximizeIcon } from "lucide/dist/esm/icons/maximize-2.mjs";
export { default as restoreIcon } from "lucide/dist/esm/icons/minimize-2.mjs";
export { default as commandPaletteIcon } from "lucide/dist/esm/icons/command.mjs";
export { default as chatIcon } from "lucide/dist/esm/icons/message-square.mjs";
export { default as voiceIcon } from "lucide/dist/esm/icons/mic.mjs";
export { default as voiceOffIcon } from "lucide/dist/esm/icons/mic-off.mjs";

// More actions
export { default as editIcon } from "lucide/dist/esm/icons/pencil.mjs";
export { default as runIcon } from "lucide/dist/esm/icons/play.mjs";
export { default as pauseIcon } from "lucide/dist/esm/icons/pause.mjs";
export { default as stopIcon } from "lucide/dist/esm/icons/square.mjs";
export { default as interruptIcon } from "lucide/dist/esm/icons/hand.mjs";
export { default as retryIcon } from "lucide/dist/esm/icons/rotate-ccw.mjs";
export { default as undoIcon } from "lucide/dist/esm/icons/undo-2.mjs";
export { default as submitIcon } from "lucide/dist/esm/icons/corner-down-left.mjs";
export { default as downloadIcon } from "lucide/dist/esm/icons/download.mjs";
export { default as uploadIcon } from "lucide/dist/esm/icons/upload.mjs";
export { default as closeIcon } from "lucide/dist/esm/icons/x.mjs";
export { default as menuIcon } from "lucide/dist/esm/icons/menu.mjs";

// More signs
export { default as helpIcon } from "lucide/dist/esm/icons/circle-question-mark.mjs";
export { default as lockedIcon } from "lucide/dist/esm/icons/lock.mjs";
export { default as timeIcon } from "lucide/dist/esm/icons/timer.mjs";
export { default as dateIcon } from "lucide/dist/esm/icons/calendar.mjs";
export { default as labelIcon } from "lucide/dist/esm/icons/tag.mjs";
export { default as lightIcon } from "lucide/dist/esm/icons/sun.mjs";
export { default as darkIcon } from "lucide/dist/esm/icons/moon.mjs";
export { default as languageIcon } from "lucide/dist/esm/icons/languages.mjs";
export { default as backIcon } from "lucide/dist/esm/icons/arrow-left.mjs";
