import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Button, buttonClass } from "../../ui/Button";
import { Kibi } from "../../ui/Kibi";
import { useTasks } from "../tasks/queries";
import "./dashboard.css";

const storageKey = (userId: string) => `kindevai.firstMergeSeen.${userId}`;

function seen(userId: string): boolean {
  try {
    return window.localStorage.getItem(storageKey(userId)) !== null;
  } catch {
    return false; // storage blocked: the card stays dismissible for this view
  }
}

/**
 * Kibi's success moment for the first merged change (KIN-162): shown on the Overview while exactly one task is
 * COMPLETED (all its pull requests merged into dev), until this user dismisses it in this browser. KIN-201: the rule is
 * the real state, not the browser's flag alone — an installation that merged before (the demo seed has 12 completed
 * tasks) has no first merge to celebrate, in any browser.
 */
export function FirstMergeCard({ userId, onSettled }: { userId: string; onSettled?: () => void }) {
  const [dismissed, setDismissed] = useState(() => seen(userId));
  // KIN-187 (onSettled must be a stable callback): the Overview reveals its content once it knows whether this card shows, so nothing moves under it.
  useEffect(() => {
    if (dismissed) onSettled?.();
  }, [dismissed, onSettled]);
  if (dismissed) return null; // seen before: no request at all
  return <Celebration userId={userId} onDismiss={() => setDismissed(true)} onSettled={onSettled} />;
}

function Celebration({ userId, onDismiss, onSettled }: { userId: string; onDismiss: () => void; onSettled?: () => void }) {
  const { t } = useTranslation();
  const completed = useTasks({ projectId: "", state: "COMPLETED" }, false);
  const settled = !completed.isPending;
  useEffect(() => {
    if (settled) onSettled?.();
  }, [settled, onSettled]);
  const only = completed.data?.tasks.length === 1 ? completed.data.tasks[0]! : null;
  if (!only) return null;
  const dismiss = () => {
    try {
      window.localStorage.setItem(storageKey(userId), new Date().toISOString());
    } catch {
      // storage blocked: hidden for this view only
    }
    onDismiss();
  };
  return (
    <section className="card first-merge" aria-labelledby="first-merge-title">
      <Kibi mood="success" />
      <div>
        <h2 id="first-merge-title">{t("overview.firstMergeTitle")}</h2>
        <p>{t("overview.firstMergeText")}</p>
        <div className="form-actions">
          <Link className={buttonClass("secondary")} to={`/tasks/${encodeURIComponent(only.id)}`}>
            {t("overview.firstMergeOpen")}
          </Link>
          <Button variant="ghost" onClick={dismiss}>
            {t("overview.firstMergeDismiss")}
          </Button>
        </div>
      </div>
    </section>
  );
}
