import { useTranslation } from "react-i18next";
import type { ApprovalState, RiskLevel } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { RISK_LOOK } from "./riskLook";

const TONE: Record<ApprovalState, Tone> = { pending: "warning", approved: "success", rejected: "danger", superseded: "neutral" };

/** The risk level by its short name, with its own icon and tone (never colour alone). */
export function RiskBadge({ risk }: { risk: RiskLevel }) {
  return <Badge {...RISK_LOOK[risk]}>{risk}</Badge>;
}

export function StateBadge({ state }: { state: ApprovalState }) {
  const { t } = useTranslation();
  return (
    <Badge tone={TONE[state]} className={`approval-${state}`}>
      {t(`approvals.state_${state}`)}
    </Badge>
  );
}
