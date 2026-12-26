import type { RiskLevel } from "../../api/types";
import type { Tone } from "../../ui/Badge";
import type { IconNode } from "../../ui/Icon";
import { riskHighIcon, riskLowIcon, riskMediumIcon, riskNoneIcon } from "../../ui/ownIcons";

/** How a risk level looks wherever it is named: on the plan and where its approval is asked for (KIN-686). */
export const RISK_LOOK: Record<RiskLevel, { icon: IconNode; tone: Tone }> = {
  L0: { icon: riskNoneIcon, tone: "neutral" },
  L1: { icon: riskLowIcon, tone: "neutral" },
  L2: { icon: riskMediumIcon, tone: "warning" },
  L3: { icon: riskHighIcon, tone: "danger" },
};
