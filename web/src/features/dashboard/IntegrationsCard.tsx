import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { ConnectionCheck } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Card } from "../../ui/Card";
import { ErrorState } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useDemo } from "../demo/api"; // already in the shell (DemoBadge)
import { useIntegrations } from "../integrations/queries";
import { useTelegramSettings } from "../telegram/queries";
import { Skeleton } from "../../ui/Skeleton";

type Status = "connected" | "failed" | "missing" | "demo";

const status = (configured: boolean, check?: ConnectionCheck): Status =>
  !configured ? "missing" : check?.status === "failed" ? "failed" : "connected";

const TONE = { connected: "success", failed: "danger", missing: "warning", demo: "neutral" } as const;

/**
 * The real state of YouTrack, GitHub and the Telegram bot (Owner); anything missing links to the setup guide. In demo
 * mode (KIN-183) the demo answers for every integration itself, so each reads "Demo" and nothing asks for setup.
 */
export function IntegrationsCard() {
  const { t } = useTranslation();
  const demo = useDemo();
  const integ = useIntegrations();
  const tg = useTelegramSettings();
  const failed = [integ, tg].find((q) => q.isError);
  const of = (configured: boolean, check?: ConnectionCheck): Status => (demo ? "demo" : status(configured, check));
  const rows: { name: string; status: Status }[] =
    integ.data && tg.data
      ? [
          { name: "YouTrack", status: of(integ.data.youtrack !== null, integ.data.youtrack?.check) },
          { name: "GitHub", status: of(integ.data.github !== null, integ.data.github?.check) },
          { name: t("overview.telegramBot"), status: of(tg.data.configured) },
        ]
      : [];
  const allSet = rows.length > 0 && rows.every((r) => r.status === "connected" || r.status === "demo");
  return (
    <Card
      title={t("overview.integrationsTitle")}
      className="integrations-card"
      tone={allSet || rows.length === 0 ? undefined : "warn"}
      footer={
        rows.length > 0 &&
        (allSet ? <Link to="/integrations">{t("overview.manageIntegrations")}</Link> : <Link to="/setup">{t("overview.finishSetup")}</Link>)
      }
    >
      {failed ? (
        <ErrorState message={errorMessage(t, failed.error)} onRetry={() => [integ, tg].forEach((q) => q.isError && void q.refetch())} />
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
