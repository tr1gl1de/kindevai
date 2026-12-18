import { useCallback, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Alert } from "../../api/types";
import { loadFullCatalogue } from "../../i18n";
import { buttonClass } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { NameText } from "../../ui/CliText";
import { RelativeTime } from "../../ui/RelativeTime";
import { useHighlightNew } from "../../ui/useHighlightNew";
import { useMediaQuery } from "../../ui/useMediaQuery";
import { Counted } from "./Counted";
import { Facts } from "./Facts";
import { LoadProblem } from "./LoadProblem";
import { isOpenFor } from "../inbox/waiting";
import type { useWaitingItems } from "./api";
import { useOnDemand } from "./useOnDemand";
import type { WaitingItem } from "./waiting";

export const SHOWN = 5;
const SHOWN_PHONE = 3;

type Waiting = ReturnType<typeof useWaitingItems>;
type AlertText = (a: Alert) => string;

/**
 * An alert's own words (alerts/alertText) with their strings, loaded with the first alert: they are not in the first
 * visit. null: they did not arrive, and an alert is told by what it is about.
 */
export function useAlertTexts(needed: boolean): AlertText | null | undefined {
  const { t, i18n } = useTranslation();
  const load = useCallback(() => Promise.all([import("../alerts/alertText"), loadFullCatalogue(i18n)]).then(([m]) => m.alertText), [i18n]);
  const { got } = useOnDemand(load, needed);
  return got && got(t, i18n.language);
}

/**
 * KIN-273: what needs the user, first on the page: at most five things (three on a phone), the most urgent on top with
 * the page's one primary button. The three lists behind it are one click away with their counts.
 */
export function WaitingCard({ waiting, owner, alertText, primary }: { waiting: Waiting; owner: boolean; alertText: AlertText | null | undefined; primary: boolean }) {
  const { t } = useTranslation();
  const { items, inbox, approvals, blockers, alerts, integrations } = waiting;
  const shown = items.slice(0, useMediaQuery("(max-width: 767.98px)") ? SHOWN_PHONE : SHOWN);
  const list = useRef<HTMLUListElement>(null);
  useHighlightNew(list, items.map((i) => i.key)); // all of them: one that moves up into view is no news
  // The Owner's broken connections wait for them too; without that answer "nothing waits" would be a guess.
  const queries = owner ? [approvals, blockers, alerts, integrations] : [approvals, blockers, alerts];
  // The numbers of the menu and of the filters behind the links; a broken connection is in neither.
  const open = alerts.data?.filter(isOpenFor).length ?? 0;
  const decisions = inbox.filter((i) => i.entries.some((e) => e.type === "approval" && e.ready)).length;
  const held = blockers.data?.summary;
  return (
    <Card
      title={<Counted n={items.length}>{t("nav.inbox")}</Counted>}
      className="waiting-card"
      actions={
        <>
          {decisions > 0 && <Link to="/approvals">{t("overview.waitingApprovals", { count: decisions })}</Link>}
          {!!held?.total && (
            <Link to={held.mine > 0 ? "/blockers?mine=1" : "/blockers"}>{t("overview.waitingBlockers", { total: held.total, mine: held.mine })}</Link>
          )}
          {open > 0 && <Link to="/alerts">{t("overview.waitingAlerts", { count: open })}</Link>}
        </>
      }
    >
      <LoadProblem queries={queries} />
      {items.length === 0 ? (
        !queries.some((q) => q.isError) && <p className="muted">{t("overview.waitingNone")}</p>
      ) : (
        <ul className="plain-list overview-list arrivals" aria-label={t("nav.inbox")} ref={list}>
          {shown.map((i, n) => (
            <Row key={i.key} i={i} alertText={alertText} primary={primary && n === 0} />
          ))}
        </ul>
      )}
      {items.length > shown.length && (
        <p><Link className="touch-link" to="/inbox">{t("overview.waitingAll", { count: items.length })}</Link></p>
      )}
    </Card>
  );
}

function Row({ i, alertText, primary }: { i: WaitingItem; alertText: AlertText | null | undefined; primary: boolean }) {
  const { t } = useTranslation();
  const a = i.alert;
  const approval = i.what === "approval_plan" || i.what === "approval_merge" || i.what === "approval_scope" ? i.what : null;
  const title = i.title ?? (a && (alertText ? alertText(a) : t("overview.waitingAlert", { subject: a.names?.[a.subject] ?? a.subject })));
  return (
    <li className="waiting-row">
      <p className="overview-list-title"><NameText>{title ?? ""}</NameText></p>
      <Facts>
        {/* An approval's button says what is asked. */}
        {i.what === "integration" ? t("overview.integration_failed") : i.what !== "alert" && !approval && t(`blockers.kind_${i.what}`)}
        {i.project}
        {i.risk && t("overview.waitingRisk", { level: i.risk })}
        {i.since && <RelativeTime iso={i.since} />}
      </Facts>
      <Link className={buttonClass(primary ? "primary" : "secondary", "sm")} to={i.href}>
        {approval ? t(`overview.review_${approval}`) : t("overview.open")}
        <span className="visually-hidden">: {title}</span>
      </Link>
    </li>
  );
}
