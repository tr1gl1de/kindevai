import { Navigate, useLocation } from "react-router";

/** The tabs of the server's page before KIN-275, by where their content is now; resources is the first tab. */
const TAB: Record<string, string | undefined> = { resources: undefined, inventory: "access", workloads: "github", policies: "limits" };

/**
 * /servers… and /runners… became /machines… (KIN-275): bookmarks, links in Telegram messages and in the docs keep
 * their machine, their tab and everything else in the address.
 */
export function OldMachineAddress() {
  const { pathname, search, hash } = useLocation();
  const params = new URLSearchParams(search);
  const tab = params.get("tab");
  if (tab !== null && Object.hasOwn(TAB, tab)) {
    const now = TAB[tab];
    if (now) params.set("tab", now);
    else params.delete("tab");
  }
  return <Navigate replace to={{ pathname: pathname.replace(/^\/(servers|runners)(?=\/|$)/, "/machines"), search: params.toString(), hash }} />;
}
