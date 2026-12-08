import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { ConnectionCheck } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Card } from "../../ui/Card";
import { ErrorState } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useIntegrations } from "../integrations/queries";
import { useTelegramSettings } from "../telegram/queries";
import { Skeleton } from "../../ui/Skeleton";

type Status = "connected" | "failed" | "missing";

const status = (configured: boolean, check?: ConnectionCheck): Status =>
  !configured ? "missing" : check?.status === "failed" ? "failed" : "connected";

const TONE = { connected: "success", failed: "danger", missing: "warning" } as const;

/** The real state of YouTrack, GitHub and the Telegram bot (Owner); anything missing links to the setup guide. */
export function IntegrationsCard() {
  const { t } = useTranslation();
  const integ = useIntegrations();
  const tg = useTelegramSettings();
  const failed = [integ, tg].find((q) => q.isError);
  const rows: { name: string; status: Status }[] =
    integ.data && tg.data
      ? [
          { name: "YouTrack", status: status(integ.data.youtrack !== null, integ.data.youtrack?.check) },
          { name: "GitHub", status: status(integ.data.github !== null, integ.data.github?.check) },
          { name: t("overview.telegramBot"), status: status(tg.data.configured) },
        ]
      : [];
  const allSet = rows.length > 0 && rows.every((r) => r.status === "connected");
  return (
    <Card
      title={t("overview.integrationsTitle")}
      tone={rows.some((r) => r.status !== "connected") ? "warn" : undefined}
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
              <Badge tone={TONE[r.status]}>{t(`overview.integration_${r.status}`)}</Badge>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
