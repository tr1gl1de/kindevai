// KIN-273: what stands below the Overview's first screen, loaded right after it: the first visit does not carry it.
// KIN-643: the folded blocks and the first merge card too. The page waits for this chunk under its skeleton, so nothing
// moves when it comes.
export { ActivityFeed, AgentHoursChart, TasksByState } from "./Activity";
export { IntegrationsCard } from "./IntegrationsCard";
export { MemberStartsNotice } from "./MemberStartsNotice"; // KIN-384
export { SinceVisit } from "./SinceVisit"; // KIN-584
export { ProjectChatEntry } from "./ProjectChatEntry"; // KIN-575: in the heading, not below it
export { CapacityCard } from "./CapacityCard";
export { FirstMergeCard } from "./FirstMergeCard";
export { KpiCard, KpiRow } from "./KpiRow";
