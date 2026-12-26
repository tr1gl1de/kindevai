import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { CLIUsageSnapshot, Runner } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Meter } from "../../ui/Meter";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { Skeleton } from "../../ui/Skeleton";
import { useRefreshUsage, useRunnerUsage } from "./api";
import { SnapshotBadge, useClock } from "./UsageSummary";
import { cliName, formatAgo, formatClock, formatPercent, formatReset, formatWait, windowLabel, windowTone } from "./usage";
import "./runners.css";

// KIN-143: CLI subscription limits (KIN-142 snapshots) on the runner page. Owner only, like the runner API; the short
// forms are in UsageSummary.tsx.

/** The runner page's "CLI limits" card: one block per CLI with a meter per window, and the Owner's Refresh. */
export function CliUsageSection({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const usage = useRunnerUsage(runner.id);
  const data = useShownData(usage);
  const refresh = useRefreshUsage(runner.id);
  const notify = useNotify();
  const [now, tick] = useClock(15_000);
  const [cooldownUntil, setCooldownUntil] = useState<number | null>(null);
  const [error, setError] = useState<string>();
  const remainingMs = cooldownUntil === null ? 0 : cooldownUntil - now.getTime();
  const coolingDown = remainingMs > 0;

  // The cooldown counts from the click, so the clock is read again with it.
  function startCooldown(secs: number) {
    setCooldownUntil(Date.now() + secs * 1000);
    tick();
  }

  async function onRefresh() {
    setError(undefined);
    try {
      await refresh.mutateAsync(undefined);
      startCooldown(usage.data?.refreshMinSeconds ?? 300);
      notify(t("cliUsage.refreshRequested"));
    } catch (err) {
      if (isApiError(err, "refresh_too_soon")) {
        const secs = Number(err.body?.retryAfterSec) || (usage.data?.refreshMinSeconds ?? 300);
        startCooldown(secs);
      } else setError(errorMessage(t, err));
    }
  }

  const actions = runner.status === "approved" && (
    <Button size="sm" onClick={() => void onRefresh()} loading={refresh.isPending} loadingText={t("form.submitting")}
      disabled={coolingDown} aria-describedby="cli-usage-refresh-note">
      {t("cliUsage.refresh")}
    </Button>
  );

  return (
    <Card flat title={t("cliUsage.title")} actions={actions} className="page-section cli-usage">
      {runner.status === "approved" && (
        <p id="cli-usage-refresh-note" className="muted small">
          {coolingDown
            ? t("cliUsage.refreshCooldown", { in: formatWait(remainingMs, i18n.language) })
            : t("cliUsage.refreshHint", { in: formatWait((usage.data?.refreshMinSeconds ?? 300) * 1000, i18n.language) })}
        </p>
      )}
      <FormAlert message={error} />
      {usage.isPending ? (
        <Skeleton variant="text" lines={3} />
      ) : !data ? (
        <ErrorState message={errorMessage(t, usage.error)} onRetry={() => void usage.refetch()} />
      ) : data.snapshots.length === 0 ? (
        <EmptyState title={t("cliUsage.empty")} level={3}>
          <p className="muted">{t("cliUsage.emptyHint")}</p>
        </EmptyState>
      ) : (
        <div className="usage-clis">
          {data.snapshots.map((s) => (
            <CliBlock key={s.cli} snapshot={s} now={now} />
          ))}
        </div>
      )}
    </Card>
  );
}

function CliBlock({ snapshot: s, now }: { snapshot: CLIUsageSnapshot; now: Date }) {
  const { t, i18n } = useTranslation();
  const id = useId();
  const lng = i18n.language;
  const facts = [
    t(`cliUsage.source_${s.source}`),
    s.account && t("cliUsage.account", { account: s.account }),
    !s.stale && t("cliUsage.updated", { ago: formatAgo(t, s.ageSeconds, lng) }),
  ].filter(Boolean);
  return (
    <section className={`usage-cli${s.stale ? " stale" : ""}`} aria-labelledby={id}>
      <div className="usage-cli-head">
        <h3 id={id} className="heading-text">{cliName(s.cli)}</h3>
        <SnapshotBadge snapshot={s} />
      </div>
      <p className="muted small">{facts.join(" · ")}</p>
      {s.windows.map((w) => (
        <Meter key={w.kind} label={windowLabel(t, w.kind)} value={w.usedPercent} valueText={formatPercent(t, w.usedPercent, lng)}
          tone={windowTone(w, s.stale)}>
          {formatReset(t, w, now, lng)}
        </Meter>
      ))}
      {s.heldUntil && !s.stale && (
        <p className="warning small">{t("cliUsage.heldUntil", { at: formatClock(new Date(s.heldUntil), now, lng) })}</p>
      )}
    </section>
  );
}
