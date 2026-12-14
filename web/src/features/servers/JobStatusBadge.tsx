import { useTranslation } from "react-i18next";
import type { ProvisioningStatus } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";

const TONE: Record<ProvisioningStatus, Tone> = {
  checking: "info",
  awaiting_confirmation: "warning",
  installing: "info",
  succeeded: "success",
  failed: "danger",
  cancelled: "neutral",
};

/** Where an addition over SSH stands, as text. */
export function JobStatusBadge({ status }: { status: ProvisioningStatus }) {
  const { t } = useTranslation();
  return <Badge tone={TONE[status]}>{t(`provision.status_${status}`)}</Badge>;
}
