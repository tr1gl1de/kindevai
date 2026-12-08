import type { TFunction } from "i18next";

// KIN-184: the mock planner and the mock agent (the demo's and developers' stand-ins for the AI) read as product copy
// on stage — "Simulated planner" / "Simulated agent" in EN and RU — never as the raw "mock-planner" / "mock".

/** The author of a plan revision: the simulated planner, or the user's login. */
export const authorLabel = (t: TFunction, createdBy: string): string =>
  createdBy === "mock-planner" ? t("demo.planner") : createdBy;

/** The agent (CLI adapter) of an attempt: the simulated agent, or the CLI's name. */
export const agentLabel = (t: TFunction, agent: string): string => (agent === "mock" ? t("demo.agent") : agent);
