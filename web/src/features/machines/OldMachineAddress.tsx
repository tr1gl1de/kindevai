import { Navigate, useLocation } from "react-router";

/** The tabs of the server's page before KIN-275, by where their content is now; resources is the first tab. */
const TAB: Record<string, string | undefined> = { resources: undefined, inventory: "access", workloads: "github", policies: "limits" };

/**
 * /servers… and /runners… became /machines… (KIN-275): bookmarks, links in Telegram messages and in the docs keep
 * their machine, their tab and everything else in the address.
 */
export function OldMachineAddress() {
  const { pathname, search, hash, key, state } = useLocation();
  const params = new URLSearchParams(search);
  const tab = params.get("tab");
  if (tab !== null && Object.hasOwn(TAB, tab)) {
    const now = TAB[tab];
    if (now) params.set("tab", now);
    else params.delete("tab");
  }
  // Opened first, e.g. from a message: Telegram's Back button then leads to the list (features/telegram/buttons.ts).
  const origin: unknown = key === "default" ? { tgFirst: true } : state;
  return <Navigate replace state={origin} to={{ pathname: pathname.replace(/^\/(servers|runners)(?=\/|$)/, "/machines"), search: params.toString(), hash }} />;
}
