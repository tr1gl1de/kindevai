import { useCallback, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Alert } from "../../api/types";
import { loadFullCatalogue } from "../../i18n";
import { buttonClass } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { NameText } from "../../ui/CliText";
import { RelativeTime } from "../../ui/RelativeTime";
import { EmptyState } from "../../ui/feedback";
import { useHighlightNew } from "../../ui/useHighlightNew";
import { useMediaQuery } from "../../ui/useMediaQuery";
import { Counted } from "./Counted";
import { Facts } from "./Facts";
import { LoadProblem } from "./LoadProblem";
import { isOpenFor } from "../inbox/waiting";
import type { useWaitingItems } from "./api";
import { useOnDemand } from "./useOnDemand";
import { newSince, type WaitingItem } from "./waiting";

export const SHOWN = 5;
const SHOWN_PHONE = 3;

/** How many rows the card shows on this screen. */
export const useShownWaiting = () => (useMediaQuery("(max-width: 767.98px)") ? SHOWN_PHONE : SHOWN);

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
 * KIN-273: what needs the user, first on the page: at most five things (three on a phone), the most urgent on top. Every
 * row's button looks the same: the order says what comes first (KIN-567). The three lists behind it are one click away with their counts.
 */
export function WaitingCard({ waiting, owner, alertText, since }: {
  waiting: Waiting;
  owner: boolean;
  alertText: AlertText | null | undefined;
  /** KIN-584: what started to wait after it is marked new. */
  since?: string;
}) {
  const { t } = useTranslation();
  const { items, inbox, approvals, blockers, alerts, integrations } = waiting;
  const shown = items.slice(0, useShownWaiting());
  // KIN-584: "New" on every row would say nothing, so rows are marked only while some are new and some are not.
  const fresh = items.filter((i) => newSince(i, since));
  const marked = fresh.length < items.length ? fresh : [];
  const list = useRef<HTMLUListElement>(null);
  useHighlightNew(list, items.map((i) => i.key)); // all of them: one that moves up into view is no news
  // The Owner's broken connections wait for them too; without that answer "nothing waits" would be a guess.
  const queries = owner ? [approvals, blockers, alerts, integrations] : [approvals, blockers, alerts];
  // The numbers of the menu and of the filters behind the links; a broken connection is in neither.
  const open = alerts.data?.filter(isOpenFor).length ?? 0;
  const decisions = inbox.filter((i) => i.entries.some((e) => e.type === "approval" && e.ready)).length;
  const held = blockers.data?.summary;
  return (
    <Section
      title={<Counted n={items.length}>{t("nav.inbox")}</Counted>}
      className="waiting-card"
      block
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
        !queries.some((q) => q.isError) && (
          <EmptyState title={t("overview.waitingNone")} mood="none" level={3} action={<Link className={buttonClass("secondary", "sm")} to="/tasks">{t("overview.openTasks")}</Link>} />
        )
      ) : (
        <ul className="plain-list overview-list arrivals" aria-label={t("nav.inbox")} ref={list}>
          {shown.map((i) => (
            <Row key={i.key} i={i} alertText={alertText} isNew={marked.includes(i)} />
          ))}
        </ul>
      )}
      {items.length > shown.length && (
        <p><Link to="/inbox" className="touch-link tap-link">{t("overview.waitingAll", { count: items.length })}</Link></p>
      )}
    </Section>
  );
}

function Row({ i, alertText, isNew }: { i: WaitingItem; alertText: AlertText | null | undefined; isNew: boolean }) {
  const { t } = useTranslation();
  const a = i.alert;
  const approval = i.what === "approval_plan" || i.what === "approval_merge" || i.what === "approval_scope" ? i.what : null;
  const title = i.title ?? (a && (alertText ? alertText(a) : t("overview.waitingAlert", { subject: a.names?.[a.subject] ?? a.subject })));
  return (
    <li className="waiting-row">
      <p className="overview-list-title"><NameText>{title ?? ""}</NameText></p>
      <Facts>
        {isNew && <strong className="waiting-new">{t("overview.sinceNew")}</strong>}
        {/* An approval's button says what is asked. */}
        {i.what === "integration" ? t("overview.integration_failed") : i.what !== "alert" && !approval && t(`blockers.kind_${i.what}`)}
        {i.project}
        {i.risk && t("overview.waitingRisk", { level: i.risk })}
        {i.since && <RelativeTime iso={i.since} />}
      </Facts>
      <Link className={buttonClass("secondary", "sm")} to={i.href}>
        {approval ? t(`overview.review_${approval}`) : t("overview.open")}
        <span className="visually-hidden">: {title}</span>
      </Link>
    </li>
  );
}
