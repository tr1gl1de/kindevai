import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { BlockerList } from "../../api/types";
import { holdsByTask } from "./ownerState";

const HOLDS_POLL_MS = 15_000;

/**
 * What holds the visible tasks (KIN-590), for lists whose API gives only the state: the same read as the Blockers page.
 * Without an answer (`loading`, or a failure) a state is told by its own reason. `known`: the answer came and is whole.
 */
export function useHolds(enabled = true) {
  const q = useQuery({
    queryKey: ["blockers", ""] as const,
    meta: { scope: "blockers" },
    queryFn: ({ signal }) => api<BlockerList>("GET", "/api/blockers", undefined, signal),
    enabled,
    refetchInterval: HOLDS_POLL_MS,
    refetchIntervalInBackground: false,
  });
  const blockers = q.data?.blockers;
  const byTask = useMemo(() => holdsByTask(blockers), [blockers]);
  return { byTask, blockers, loading: enabled && q.isPending && q.errorUpdateCount === 0, known: !!q.data && !q.data.truncated };
}
