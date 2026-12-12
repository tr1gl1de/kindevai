import { useTranslation } from "react-i18next";
import type { Runner } from "../../api/types";
import { Badge } from "../../ui/Badge";

/** KIN-231: the server's agent release and, when it is older than the Control Plane's, a text badge saying so. */
export function AgentVersion({ runner: r }: { runner: Runner }) {
  const { t } = useTranslation();
  const version = r.agentVersion || r.version;
  return (
    <span className="agent-version">
      <span>{version || t("servers.unknown")}</span>
      {r.agentStatus === "outdated" && (
        <Badge tone="warning" className="agent-outdated">
          <span title={t("servers.agentOutdatedHint", { version: r.controlPlaneVersion ?? "" })}>{t("servers.agentOutdated")}</span>
        </Badge>
      )}
    </span>
  );
}
