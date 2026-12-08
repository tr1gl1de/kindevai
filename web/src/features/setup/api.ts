import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { SetupGuide } from "../../api/types";
import { useIntegrations } from "../integrations/queries";
import { useProjects } from "../projects/api";
import { useRunners } from "../runners/queries";
import { useTelegramLink, useTelegramSettings } from "../telegram/queries";
import { deriveSteps, type SetupFacts, type Step } from "./steps";

/** Also invalidated when a repository is added or removed (integrations/api). */
export const guideKey = ["setup-guide"] as const;

/** How often the runner step looks for the new machine while it waits for it (KIN-146). */
export const RUNNER_POLL_MS = 3000;

/** Whether the Owner dismissed the "Finish setup" guide (installation-wide, Owner only). */
export function useSetupGuide(enabled = true) {
  return useQuery({
    queryKey: guideKey,
    enabled,
    queryFn: ({ signal }) => api<SetupGuide>("GET", "/api/setup/guide", undefined, signal),
  });
}

export function useDismissSetupGuide() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<SetupGuide>("POST", "/api/setup/guide/dismiss"),
    onSuccess: (g) => qc.setQueryData(guideKey, g),
  });
}

export interface SetupProgress {
  steps: Step[] | null;
  pending: boolean;
  error: unknown;
  refetch: () => void;
}

/**
 * The setup steps derived from the real state, read through the existing APIs (projects, GitHub App and repositories,
 * runners, Telegram). runnerPoll keeps the runner list live while the runner step waits for a machine.
 */
export function useSetupProgress(runnerPoll?: number): SetupProgress {
  const projects = useProjects();
  const integrations = useIntegrations();
  const runners = useRunners(runnerPoll);
  const telegram = useTelegramSettings();
  const link = useTelegramLink();
  const guide = useSetupGuide(); // the server answers "any repository registered" for every project (KIN-162)
  const all = [projects, integrations, runners, telegram, link, guide];
  // Only a read that never succeeded counts: a failed background refetch keeps the last data (and the page with any
  // one-time token or typed input on it).
  const failed = all.find((q) => q.isError && q.data === undefined);
  const pending = all.some((q) => q.isPending);
  let steps: Step[] | null = null;
  if (!pending && !failed) {
    const facts: SetupFacts = {
      projects: projects.data!.length,
      githubApp: integrations.data!.github !== null,
      hasRepository: guide.data!.hasRepository,
      runnersApproved: runners.data!.filter((r) => r.status === "approved").length,
      telegramConfigured: telegram.data!.configured,
      telegramLinked: link.data!.identity !== null,
    };
    steps = deriveSteps(facts);
  }
  return {
    steps,
    pending,
    error: failed?.error ?? null,
    refetch: () => all.filter((q) => q.isError).forEach((q) => void q.refetch()),
  };
}
