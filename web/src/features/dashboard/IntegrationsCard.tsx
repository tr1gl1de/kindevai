import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { ConnectionCheck } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Card } from "../../ui/Card";
import { ErrorState } from "../../ui/feedback";
import { coreErrorMessage } from "../../ui/coreErrors";
import { useDemo } from "../demo/api"; // already in the shell (DemoBadge)
import { useIntegrations } from "../integrations/queries";
import { useSetupGuide } from "../setup/api"; // already on the Overview (SetupBanner)
import { useTelegramSettings } from "../telegram/queries";
import { Skeleton } from "../../ui/Skeleton";

type Status = "connected" | "failed" | "missing" | "unused" | "demo";

const status = (configured: boolean, check?: ConnectionCheck): Status =>
  !configured ? "missing" : check?.status === "failed" ? "failed" : "connected";

const TONE = { connected: "success", failed: "danger", missing: "warning", unused: "neutral", demo: "neutral" } as const;

/**
 * The real state of YouTrack, GitHub and the Telegram bot (Owner); a missing GitHub or bot links to the setup guide. A
 * missing YouTrack is fine while every project uses the built-in board (KIN-268). In demo mode (KIN-183) the demo
 * answers for every integration itself, so each reads "Demo" and nothing asks for setup.
 */
export function IntegrationsCard() {
  const { t } = useTranslation();
  const demo = useDemo();
  const integ = useIntegrations();
  const tg = useTelegramSettings();
  const guide = useSetupGuide();
  const failed = [integ, tg].find((q) => q.isError);
  const of = (configured: boolean, check?: ConnectionCheck): Status => (demo ? "demo" : status(configured, check));
  const rows: { name: string; status: Status }[] =
    integ.data && tg.data && !guide.isPending
      ? [
          { name: "YouTrack", status: !demo && !integ.data.youtrack && guide.data?.usesYouTrack === false ? "unused" : of(integ.data.youtrack !== null, integ.data.youtrack?.check) },
          { name: "GitHub", status: of(integ.data.github !== null, integ.data.github?.check) },
          { name: t("overview.telegramBot"), status: of(tg.data.configured) },
        ]
      : [];
  const allSet = rows.every((r) => r.status !== "missing" && r.status !== "failed");
  // The guide sets up GitHub and the bot; YouTrack and a failed check are fixed on the Integrations page.
  const inGuide = rows.slice(1).some((r) => r.status === "missing");
  return (
    <Card
      title={t("overview.integrationsTitle")}
      className="integrations-card"
      tone={allSet ? undefined : "warn"}
      footer={
        rows.length > 0 &&
        (inGuide ? <Link to="/setup">{t("overview.finishSetup")}</Link> : <Link to="/integrations">{t("overview.manageIntegrations")}</Link>)
      }
    >
      {failed ? (
        <ErrorState message={coreErrorMessage(t, failed.error)} onRetry={() => [integ, tg].forEach((q) => q.isError && void q.refetch())} />
      ) : rows.length === 0 ? (
        <Skeleton lines={2} />
      ) : (
        <ul className="integration-status" aria-label={t("overview.integrationStatus")}>
          {rows.map((r) => (
            <li key={r.name}>
              <span>{r.name}</span>
              <Badge tone={TONE[r.status]}>{r.status === "demo" ? t("demo.integration") : t(`overview.integration_${r.status}`)}</Badge>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
