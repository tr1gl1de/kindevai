import { useEffect } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { KeptAttachments, Overview, OverviewPeriod } from "../../api/types";
import { useWaiting } from "../inbox/useWaiting";
import { waitingItems } from "./waiting";
import { useLastShown } from "../../ui/lastShown";

/** The Overview dashboard (KIN-158), refreshed every minute; the previous period stays on screen while switching. */
export function useOverview(period: OverviewPeriod) {
  const q = useQuery({
    meta: { scope: "overview" },
    queryKey: ["overview", period] as const,
    queryFn: ({ signal }) => api<Overview>("GET", `/api/overview?period=${period}`, undefined, signal),
    placeholderData: keepPreviousData,
    refetchInterval: 60_000,
  });
  return useLastShown(q, "", period, true);
}

const MINUTE_MS = 60_000;

/** What the Overview's "Waiting for you" is made of: the inbox (KIN-274) and the Owner's broken connections. */
export function useWaitingItems(owner: boolean) {
  const { items: inbox, approvals, blockers, alerts, integrations } = useWaiting(MINUTE_MS);
  return { items: waitingItems(inbox, owner ? integrations.data : undefined), inbox, approvals, blockers, alerts, integrations };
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
