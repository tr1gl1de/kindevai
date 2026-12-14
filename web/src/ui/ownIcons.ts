import type { IconNode } from "./iconNode";

// KIN-374: what Lucide has no shape for, drawn by us on its grid: 24 px, a line of 2 px, round caps and joins. Three families:
// - the cell of the honeycomb (Brand System, the comb of ui/Comb) is an agent. Whole: it works, the sign inside says on what. Dashed or
//   open: it waits, rests or is done;
// - the machine is Lucide's server with the state in its lower right corner;
// - the risk is a stair of four steps, climbed as far as the level.
// A state also has its word and its colour (WCAG 1.4.1): the signs are small at 16 px.

/** The cell: pointed top, as on the first screens. */
const cell = ["path", { d: "M12 2l8.5 5v10L12 22l-8.5-5V7Z" }] as const;

// An agent's states
export const agentQueuedIcon: IconNode = [["path", { d: "M9 3.8 12 2l3 1.8M20.5 10V7l-2.6-1.5M20.5 14v3l-2.6 1.5M15 20.2 12 22l-3-1.8M3.5 14v3l2.6 1.5M3.5 10V7l2.6-1.5" }]];
export const agentThinkingIcon: IconNode = [cell, ["path", { d: "M8 12h.01M12 12h.01M16 12h.01" }]];
export const agentWritingIcon: IconNode = [cell, ["path", { d: "M8 9.5h8M8 14.5h4" }]];
export const agentTestingIcon: IconNode = [cell, ["path", { d: "M10 8h4M11 8v3l-2.5 5h7L13 11V8" }]];
export const agentWaitingIcon: IconNode = [["path", { d: "M13.5 2.9 12 2 3.5 7v10l8.5 5 8.5-5v-6.5" }], ["circle", { cx: 19, cy: 5, r: 3 }]];
export const agentPausedIcon: IconNode = [["path", { d: "M12.5 21.7 12 22l-8.5-5V7L12 2l8.5 5v5M16.5 16v6M20.5 16v6" }]];
export const agentStuckIcon: IconNode = [cell, ["path", { d: "M12 7.5v5M12 16.5h.01" }]];
export const agentDoneIcon: IconNode = [["path", { d: "M20.5 12v5L12 22l-8.5-5V7L12 2l4 2.4M8.5 11l3.5 3.5 9.5-9.5" }]];
export const agentFailedIcon: IconNode = [cell, ["path", { d: "M9 9l6 6M15 9l-6 6" }]];

const machine = [
  ["rect", { x: 2, y: 2, width: 20, height: 8, rx: 2 }],
  ["path", { d: "M11 14H4a2 2 0 0 0-2 2v4a2 2 0 0 0 2 2h7M6 6h.01M6 18h.01" }],
] as const;
/** The runner: our program on a machine, the cell at home there. */
export const runnerIcon: IconNode = [...machine, ["path", { d: "M18 13.5l4 2.2v4.6l-4 2.2-4-2.2v-4.6Z" }]];
export const machineOnlineIcon: IconNode = [...machine, ["path", { d: "m15 18.5 2.5 2.5 4.5-5" }]];
export const machineWaitingIcon: IconNode = [...machine, ["path", { d: "M15 18h.01M18.5 18h.01M22 18h.01" }]];
export const machineUpdatingIcon: IconNode = [...machine, ["path", { d: "M18.5 22v-7M15.5 17.5l3-3 3 3" }]];
export const machinePausedIcon: IconNode = [...machine, ["path", { d: "M16.5 15v6M20.5 15v6" }]];

// A plan: a step is a cell on the line of the plan, a dependency leads from one step on to the next
export const planStepIcon: IconNode = [["path", { d: "M12 7l4.3 2.5v5L12 17l-4.3-2.5v-5ZM12 2v5M12 17v5" }]];
export const dependencyIcon: IconNode = [["path", { d: "M8 2l4.3 2.5v5L8 12 3.7 9.5v-5ZM8 12v4a2 2 0 0 0 2 2h10M17 15l3 3-3 3" }]];

// The levels of risk L0…L3: the steps not climbed stay as dots
export const riskNoneIcon: IconNode = [["path", { d: "M4 20v-3M9.3 20h.01M14.7 20h.01M20 20h.01" }]];
export const riskLowIcon: IconNode = [["path", { d: "M4 20v-3M9.3 20v-7M14.7 20h.01M20 20h.01" }]];
export const riskMediumIcon: IconNode = [["path", { d: "M4 20v-3M9.3 20v-7M14.7 20V9M20 20h.01" }]];
export const riskHighIcon: IconNode = [["path", { d: "M4 20v-3M9.3 20v-7M14.7 20V9M20 20V4" }]];
