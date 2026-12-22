import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useMe } from "../features/identity/api";
import { PinnedNotice } from "../ui/notify";
import { dismissStale, retryStale, useStale } from "../ui/stale";

/**
 * KIN-574: "this may be out of date", once however many reads failed. It stands in the stack of the notices (ui/notify),
 * so it is in the dialog on top and never over another notice.
 */
export function StaleNotices({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  const stale = useStale();
  // Nobody signed in, nothing of anybody's to be old: the sign-in page has no notice.
  const signedIn = !!useMe(false).data;
  const notice = stale && signedIn ? { message: t("app.stale"), action: t("app.refresh"), run: retryStale, close: t("app.dismiss"), dismiss: dismissStale } : null;
  return <PinnedNotice value={notice}>{children}</PinnedNotice>;
}
