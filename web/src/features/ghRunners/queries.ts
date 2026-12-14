import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { GHRunner } from "../../api/types";

// KIN-284: what the first visit (menu, project tree, Overview) reads; the pages' hooks stay in api.ts, which re-exports these.

export const ghRunnersKey = ["ghrunners"] as const;

/** Every runner (≤16 a server); refetchInterval keeps a page live (states change on the servers). */
export function useGHRunners(refetchInterval?: number) {
  return useQuery({
    queryKey: ghRunnersKey,
    refetchInterval,
    queryFn: async ({ signal }) => (await api<{ runners: GHRunner[] }>("GET", "/api/ghrunners", undefined, signal)).runners,
  });
}
