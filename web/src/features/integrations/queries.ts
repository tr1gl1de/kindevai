import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Integrations } from "../../api/types";

// KIN-190: the integrations status the Overview reads; the settings hooks stay in api.ts (which re-exports these), so
// the first visit does not download them.

export const integrationsKey = ["integrations"] as const;

/** How often the page asks for the result of a running connection test. */
export const CHECK_POLL_MS = 1500;

/** interval: how often to look again while nothing is tested (the Overview, KIN-273). */
export function useIntegrations({ enabled = true, interval = false }: { enabled?: boolean; interval?: number | false } = {}) {
  return useQuery({
    queryKey: integrationsKey,
    enabled,
    queryFn: ({ signal }) => api<Integrations>("GET", "/api/integrations", undefined, signal),
    // The test runs in the background (outbox); poll until it has a result.
    refetchInterval: (q) =>
      q.state.data?.youtrack?.check.status === "pending" || q.state.data?.youtrack?.candidate?.check.status === "pending" || q.state.data?.github?.check.status === "pending" || q.state.data?.github?.candidate?.check.status === "pending" ? CHECK_POLL_MS : interval,
  });
}

/** What members see of a project's repositories (tasks/RepositoryField). */
export const repositoryChoicesKey = (projectId: string) => ["projects", projectId, "repository-choices"] as const;
