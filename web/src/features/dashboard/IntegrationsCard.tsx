import type { UseQueryResult } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Section, type SectionFold } from "../../ui/Card";
import { coreErrorMessage } from "../../ui/coreErrors";
import { Skeleton } from "../../ui/Skeleton";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useDemo } from "../demo/api"; // already in the shell (DemoBadge)
import { useIntegrations } from "../integrations/queries";
import { CHECKED, githubStatus, INTEGRATION_TONE, type IntegrationStatus } from "../integrations/status";
import { useSetupGuide } from "../setup/guide"; // already on the Overview (SetupBanner)
import { useTelegramSettings } from "../telegram/queries";
import { useSettled } from "./api";

/**
 * The real state of YouTrack, GitHub and the Telegram bot (Owner), each on its own: one that could not be read does not
 * hide the others. A missing GitHub links to the setup guide. A missing YouTrack is fine while every project uses
 * the built-in board (KIN-268). In demo mode (KIN-183) the demo answers for every integration itself, so each reads
 * "Demo" and nothing asks for setup.
 */
export function IntegrationsCard({ onSettled, part, fold }: {
  onSettled?: () => void;
  /** KIN-486: what needs the Owner stands outside the Overview's fold, the healthy rest inside it; neither: all of it. */
  part?: "attention" | "healthy";
  fold?: SectionFold;
}) {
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
  const of = (q: Pick<UseQueryResult, "data" | "isError">, status: () => IntegrationStatus): IntegrationStatus | null => (q.data ? status() : q.isError ? "unknown" : null);
  const rows: { name: string; about?: string; status: IntegrationStatus | null }[] = [
    {
      name: "YouTrack", about: yt?.baseUrl.replace(/^https?:\/\//, ""),
      status: guide.isPending ? null : of(integrations, () => (yt ? CHECKED[yt.check.status] : !guide.data ? "unknown" : guide.data.usesYouTrack ? "missing" : "unused")),
    },
    { name: "GitHub", about: gh?.slug, status: of(integrations, () => githubStatus(gh)) },
    {
      // Nothing tests the bot's token, so its settings are not called a connection.
      name: t("overview.telegramBot"), about: bot?.configured && bot.botUsername ? `@${bot.botUsername}` : undefined,
      status: of(telegram, () => (bot?.configured ? "configured" : "missing")),
    },
  ];
  const failed = [integrations, telegram, guide].filter((q) => q.isError);
  const error = coreErrorMessage(t, failed[0]?.error);
  // What is not set up stays with the rest: the setup checklist asks for it, and the Telegram bot is optional.
  const needs = (s: IntegrationStatus | null) => !demo && (s === "failed" || s === "incomplete" || s === "unknown");
  const shown = part ? rows.filter((r) => needs(r.status) === (part === "attention")) : rows;
  const errors = part === "healthy" ? [] : failed;
  if (part && shown.length === 0 && errors.length === 0) return null;
  // The guide sets up GitHub; the rest is optional (KIN-282) and, like a failed check, starts on the Integrations page.
  const inGuide = !demo && shown.some((r) => r.name === "GitHub" && r.status === "missing");
  const missingCount = shown.filter((r) => r.status === "missing").length;
  const summary = shown.some((r) => r.status === null) ? undefined
    : demo ? t("demo.integration")
    : missingCount > 0 ? `${t("overview.integration_missing")}: ${missingCount}`
    : t("overview.summaryNoProblems");
  return (
    <Section
      block={!fold}
      fold={fold && { ...fold, summary }}
      title={t(part === "attention" ? "overview.integrationsAttention" : "overview.integrationsTitle")}
      className="integrations-card"
      actions={inGuide ? <Link to="/setup">{t("overview.finishSetup")}</Link> : <Link to="/integrations">{t("overview.manageIntegrations")}</Link>}
    >
      {shown.length > 0 && (
        <ul className="plain-list integration-status" aria-label={t("overview.integrationStatus")}>
          {shown.map((r) => (
            <li key={r.name}>
              <span className="integration-name">
                {r.name}
                {r.about && !demo && <span className="muted"> {r.about}</span>}
              </span>
              {r.status === null ? <Skeleton lines={1} /> : demo ? <Badge>{t("demo.integration")}</Badge> : <Badge tone={INTEGRATION_TONE[r.status]}>{t(`overview.integration_${r.status}`)}</Badge>}
            </li>
          ))}
        </ul>
      )}
      {errors.length > 0 && (
        <div className="overview-stale">
          <p role="alert">{failed.some((q) => !q.data) ? error : t("overview.stale", { error })}</p>
          <Button size="sm" onClick={() => failed.forEach((q) => void q.refetch())}>{t("app.retry")}</Button>
        </div>
      )}
    </Section>
  );
}
