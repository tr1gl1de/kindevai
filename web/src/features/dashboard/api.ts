import { useEffect } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { BlockerList, KeptAttachments, Overview, OverviewPeriod } from "../../api/types";
import { useAlerts } from "../alerts/api";
import { useApprovals } from "../approvals/api";
import { useIntegrations } from "../integrations/queries";
import { waitingItems } from "./waiting";

/** The Overview dashboard (KIN-158), refreshed every minute; the previous period stays on screen while switching. */
export function useOverview(period: OverviewPeriod) {
  return useQuery({
    queryKey: ["overview", period] as const,
    queryFn: ({ signal }) => api<Overview>("GET", `/api/overview?period=${period}`, undefined, signal),
    placeholderData: keepPreviousData,
    refetchInterval: 60_000,
  });
}

const MINUTE_MS = 60_000;

/** What the Overview's "Waiting for you" is made of (waiting.ts), refreshed every minute; integrations are the Owner's. */
export function useWaitingItems(owner: boolean) {
  const approvals = useApprovals("pending", MINUTE_MS);
  // The address and key of the blockers page filtered to "for me", so it opens with what is already here.
  const blockers = useQuery({
    queryKey: ["blockers", "?mine=1"] as const,
    queryFn: ({ signal }) => api<BlockerList>("GET", "/api/blockers?mine=1", undefined, signal),
    refetchInterval: MINUTE_MS,
  });
  const alerts = useAlerts("active");
  const integrations = useIntegrations({ enabled: owner, interval: MINUTE_MS });
  const items = waitingItems({
    owner, approvals: approvals.data, blockers: blockers.data?.blockers, alerts: alerts.data, ...integrations.data,
  });
  return { items, approvals, blockers, alerts, integrations };
}

/** Files from before the retention rules that an upgrade keeps for a while (KIN-297). */
export function useKeptFiles(enabled: boolean) {
  return useQuery({
    queryKey: ["kept-files"] as const,
    queryFn: ({ signal }) => api<KeptAttachments>("GET", "/api/attachments/kept", undefined, signal),
    enabled,
  });
}

/**
 * KIN-187: tells the page once the card's first answers are in (onSettled must be stable), so the page shows everything
 * in one step and nothing moves under the user.
 */
export function useSettled(loading: boolean, onSettled?: () => void) {
  useEffect(() => {
    if (!loading) onSettled?.();
  }, [loading, onSettled]);
}
