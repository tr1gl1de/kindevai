import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { SetupGuide } from "../../api/types";
import { useIntegrations } from "../integrations/queries";
import { useRunnerChecks } from "../network/runnerChecks";
import { useRunners } from "../runners/queries";
import { guideKey, useSetupGuide } from "./guide";
import { deriveSteps, setupMachine, type Machine, type Step } from "./steps";

export { guideKey, useSetupGuide } from "./guide";

/** How often the guide looks whether the open step is done. */
export const LIVE_MS = 3000;
/** How often its reminders (the menu, the Overview) look. */
export const CALM_MS = 15_000;

export function useDismissSetupGuide() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<SetupGuide>("POST", "/api/setup/guide/dismiss"),
    onSuccess: (g) => qc.setQueryData(guideKey, g),
  });
}

export interface SetupProgress {
  steps: Step[] | null;
  guide: SetupGuide | undefined;
  machine: Machine | undefined;
  pending: boolean;
  error: unknown;
  refetch: () => void;
}

/** The steps derived from the real state, read through the existing APIs and kept live at the given pace. */
export function useSetupProgress(every: number): SetupProgress {
  const guide = useSetupGuide(true, every);
  const integrations = useIntegrations({ interval: Math.max(every, CALM_MS) }); // a running test is followed closer by itself
  const runners = useRunners(every);
  const checks = useRunnerChecks(every);
  const all = [guide, integrations, runners, checks];
  // Only a read that never succeeded counts: a failed background refetch keeps the last data (and the page with any
  // one-time token or typed input on it).
  const failed = all.find((q) => q.isError && q.data === undefined);
  const known = guide.data && integrations.data && runners.data && checks.data;
  return {
    steps: known ? deriveSteps({ guide: guide.data, github: integrations.data.github, runners: runners.data, checks: checks.data }) : null,
    guide: guide.data,
    machine: runners.data && checks.data && setupMachine(runners.data, checks.data, guide.data?.repository?.projectId),
    pending: all.some((q) => q.isPending),
    error: failed?.error ?? null,
    refetch: () => all.filter((q) => q.isError).forEach((q) => void q.refetch()),
  };
}
