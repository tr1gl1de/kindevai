import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { BlockerList } from "../../api/types";
import { useAlerts } from "../alerts/queries";
import { useApprovals } from "../approvals/api";
import { useMe } from "../identity/api";
import { useIntegrations } from "../integrations/queries";
import { collectWaiting, failedConnections } from "./waiting";

const MINUTE = 60_000;

/** The blockers of the user's own tasks and those they can lift; the key is the one of the Blockers page with "For me". */
export function useMyBlockers(pollMs: number) {
  return useQuery({
    queryKey: ["blockers", "?mine=1"] as const,
    queryFn: ({ signal }) => api<BlockerList>("GET", "/api/blockers?mine=1", undefined, signal),
    refetchInterval: pollMs,
  });
}

/** What waits for the signed-in user (KIN-274): the same items for the menu's counter, the filters' and the page. */
export function useWaiting(pollMs = MINUTE) {
  // Not asked again here: the app's gate has the session, this only reads it.
  const owner = useMe(false).data?.role === "owner";
  const approvals = useApprovals("pending", pollMs);
  const blockers = useMyBlockers(pollMs);
  const alerts = useAlerts("active", pollMs);
  const join = !blockers.isError && !alerts.isError; // KIN-628: what is left of a failed list is shown, not matched
  const items = collectWaiting({ approvals: approvals.data, blockers: blockers.data?.blockers, alerts: alerts.data, owner, join });
  // The Owner's broken connections wait for them too (KIN-359); one query, shared with the Overview, so every counter agrees.
  const integrations = useIntegrations({ enabled: owner, interval: pollMs });
  const count = items.length + (owner ? failedConnections(integrations.data).length : 0);
  return { owner, approvals, blockers, alerts, integrations, items, count };
}
