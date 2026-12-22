import type { ReactNode } from "react";
import { useMe } from "../features/identity/api";
import { PinnedNotice } from "../ui/notify";
import { useStale } from "../ui/stale";

/**
 * KIN-574: "this may be out of date", once however many reads failed; without a network, that instead (KIN-581). It stands in the stack of the notices (ui/notify),
 * so it is in the dialog on top and never over another notice.
 */
export function StaleNotices({ children }: { children: ReactNode }) {
  const stale = useStale();
  // Nobody signed in, nothing of anybody's to be old: the sign-in page has no notice.
  const signedIn = !!useMe(false).data;
  return <PinnedNotice value={signedIn && stale}>{children}</PinnedNotice>;
}
