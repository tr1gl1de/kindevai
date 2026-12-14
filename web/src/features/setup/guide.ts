import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { SetupGuide } from "../../api/types";

/** Also invalidated when a repository is added or removed (integrations/api). */
export const guideKey = ["setup-guide"] as const;

/** What the guide itself knows (installation-wide, Owner only): dismissed, its repository, the sample task. */
export function useSetupGuide(enabled = true, refetchInterval: number | false = false) {
  return useQuery({
    queryKey: guideKey,
    enabled,
    refetchInterval,
    queryFn: ({ signal }) => api<SetupGuide>("GET", "/api/setup/guide", undefined, signal),
  });
}
