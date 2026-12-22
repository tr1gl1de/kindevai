import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { RunnerCheck, RunnerCheckRequest } from "../../api/types";

export const runnerChecksKey = ["network", "runner-checks"] as const;
const key = runnerChecksKey;
const path = (id: string) => `/api/network/runner-checks/${encodeURIComponent(id)}`;

/** The runners' public IPv4 checks (KIN-289, Owner), live while shown. */
export function useRunnerChecks(refetchInterval: number) {
  return useQuery({
    queryKey: key,
    refetchInterval,
    queryFn: ({ signal }) => api<RunnerCheck[]>("GET", "/api/network/runner-checks", undefined, signal),
  });
}

/** Confirms the runner's addresses, sets or lifts the skip; 403 step_up_required asks for step-up. */
export function useSetRunnerCheck(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: RunnerCheckRequest) => api<RunnerCheck>("PUT", path(id), body),
    onSuccess: (c) => {
      qc.setQueryData<RunnerCheck[]>(key, (list) => list?.map((x) => (x.runnerId === c.runnerId ? c : x)));
      void qc.invalidateQueries({ queryKey: ["network"] });
    },
  });
}

/** Asks the runner to measure its address now; the result arrives with the next poll. */
export function useRecheckRunner(id: string) {
  return useMutation({ mutationFn: () => api<void>("POST", `${path(id)}/recheck`) });
}
