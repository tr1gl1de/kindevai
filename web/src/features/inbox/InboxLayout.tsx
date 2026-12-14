import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { NavCount } from "../../app/NavLinks";
import { Tab, Tabs } from "../../app/SectionTabs";
import { buttonClass } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { blockedIcon, decisionsIcon, errorIcon, inboxIcon, queuesIcon } from "../../ui/icons";
import { PageHeader } from "../../ui/PageHeader";
import { useWaiting } from "./useWaiting";
import { groupApprovals, isOpenFor } from "./waiting";
import "./inbox.css";

/**
 * "Waiting for you" (KIN-274): one page whose filters are addresses, so the links in Telegram messages, the docs and
 * bookmarks to /approvals, /blockers and /alerts open it filtered. The heading and the filters stay while the list changes.
 */
export function InboxLayout() {
  const { t } = useTranslation();
  const { owner, approvals, blockers, alerts, items } = useWaiting();
  // What each filter shows as waiting for the user: a task with a decision and a failure is in both, in "All" once.
  const held = blockers.data?.blockers;
  const decisions = owner ? groupApprovals(approvals.data ?? [], held, owner).ready.length : 0;
  return (
    <>
      <div className="inbox-head">
        <PageHeader
          title={t("nav.inbox")}
          secondary={
            <Link to="/queues" className={buttonClass("ghost")}>
              <Icon of={queuesIcon} />
              {t("queues.title")}
            </Link>
          }
        />
      </div>
      <Tabs label={t("inbox.filters")}>
        <Tab to="/inbox" icon={inboxIcon}>
          {t("inbox.all")}
          <NavCount count={items.length} />
        </Tab>
        <Tab to="/approvals" icon={decisionsIcon}>
          {t("inbox.decisions")}
          <NavCount count={decisions} />
        </Tab>
        <Tab to="/blockers" icon={blockedIcon}>
          {t("inbox.blockers")}
          <NavCount count={held?.filter((b) => b.actionable).length ?? 0} />
        </Tab>
        <Tab to="/alerts" icon={errorIcon}>
          {t("inbox.failures")}
          <NavCount count={alerts.data?.filter(isOpenFor).length ?? 0} />
        </Tab>
      </Tabs>
    </>
  );
}
