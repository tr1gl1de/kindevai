import type { UseQueryResult } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { ConnectionCheck, GitHubApp } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { coreErrorMessage } from "../../ui/coreErrors";
import { Skeleton } from "../../ui/Skeleton";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useDemo } from "../demo/api"; // already in the shell (DemoBadge)
import { useIntegrations } from "../integrations/queries";
import { useSetupGuide } from "../setup/api"; // already on the Overview (SetupBanner)
import { useTelegramSettings } from "../telegram/queries";
import { useSettled } from "./api";

const TONE = {
  connected: "success", configured: "neutral", pending: "info", unchecked: "neutral", incomplete: "warning", failed: "danger", missing: "warning", unused: "neutral",
  unknown: "warning",
} as const satisfies Record<string, Tone>;
type Status = keyof typeof TONE;

/** What the last connection test said: saved settings alone are not a connection (KIN-273). */
const CHECKED: Record<ConnectionCheck["status"], Status> = { ok: "connected", pending: "pending", none: "unchecked", failed: "failed" };

/** A GitHub App that nobody installed, that an account suspended or that lacks a permission cannot do its work. */
const incomplete = (a: GitHubApp) => a.installations != null && (a.installations.length === 0 || a.installations.some((i) => i.suspended || i.missing.length > 0));

/**
 * The real state of YouTrack, GitHub and the Telegram bot (Owner), each on its own: one that could not be read does not
 * hide the others. A missing GitHub or bot links to the setup guide. A missing YouTrack is fine while every project uses
 * the built-in board (KIN-268). In demo mode (KIN-183) the demo answers for every integration itself, so each reads
 * "Demo" and nothing asks for setup.
 */
export function IntegrationsCard({ onSettled }: { onSettled?: () => void }) {
  const { t } = useTranslation();
  const demo = useDemo();
  // Looked at again every minute: an integration added elsewhere shows up by itself.
  const integrations = useIntegrations({ interval: 60_000 });
  const telegram = useTelegramSettings(60_000);
  const guide = useSetupGuide();
  useSettled(useFirstLoad(integrations, telegram, guide), onSettled);
  const yt = integrations.data?.youtrack;
  const gh = integrations.data?.github;
  const bot = telegram.data;
  const of = (q: Pick<UseQueryResult, "data" | "isError">, status: () => Status): Status | null => (q.data ? status() : q.isError ? "unknown" : null);
  const github = (): Status => (!gh ? "missing" : gh.check.status === "ok" && incomplete(gh) ? "incomplete" : CHECKED[gh.check.status]);
  const rows: { name: string; about?: string; status: Status | null }[] = [
    {
      name: "YouTrack", about: yt?.baseUrl.replace(/^https?:\/\//, ""),
      status: guide.isPending ? null : of(integrations, () => (yt ? CHECKED[yt.check.status] : !guide.data ? "unknown" : guide.data.usesYouTrack ? "missing" : "unused")),
    },
    { name: "GitHub", about: gh?.slug, status: of(integrations, github) },
    {
      // Nothing tests the bot's token, so its settings are not called a connection.
      name: t("overview.telegramBot"), about: bot?.configured && bot.botUsername ? `@${bot.botUsername}` : undefined,
      status: of(telegram, () => (bot?.configured ? "configured" : "missing")),
    },
  ];
  const is = (...s: Status[]) => !demo && rows.some((r) => r.status !== null && s.includes(r.status));
  const failed = [integrations, telegram, guide].filter((q) => q.isError);
  const error = coreErrorMessage(t, failed[0]?.error);
  // The guide sets up GitHub and the bot; YouTrack and a failed check are fixed on the Integrations page.
  const inGuide = !demo && rows.slice(1).some((r) => r.status === "missing");
  return (
    <Card
      title={t("overview.integrationsTitle")}
      className="integrations-card"
      tone={is("missing", "failed", "incomplete") ? "warn" : undefined}
      actions={inGuide ? <Link to="/setup">{t("overview.finishSetup")}</Link> : <Link to="/integrations">{t("overview.manageIntegrations")}</Link>}
    >
      <ul className="integration-status" aria-label={t("overview.integrationStatus")}>
        {rows.map((r) => (
          <li key={r.name}>
            <span className="integration-name">
              {r.name}
              {r.about && !demo && <span className="muted"> {r.about}</span>}
            </span>
            {r.status === null ? <Skeleton lines={1} /> : demo ? <Badge>{t("demo.integration")}</Badge> : <Badge tone={TONE[r.status]}>{t(`overview.integration_${r.status}`)}</Badge>}
          </li>
        ))}
      </ul>
      {failed.length > 0 && (
        <div className="overview-stale">
          <p role="alert">{failed.some((q) => !q.data) ? error : t("overview.stale", { error })}</p>
          <Button size="sm" onClick={() => failed.forEach((q) => void q.refetch())}>{t("app.retry")}</Button>
        </div>
      )}
    </Card>
  );
}
