import { useTranslation } from "react-i18next";
import type { ToolCalls } from "../../api/types";
import { ActivityFold } from "../../ui/ActivityFold";
import { Card } from "../../ui/Card";
import { ExternalLink } from "../../ui/ExternalLink";
import { ToolCallList } from "../../ui/ToolCalls";

/** The finish of an orchestrator turn: what was done, and the pull request when there is one. */
export interface StreamSummary {
  text: string;
  prUrl?: string;
}

/** Only an https address on the repository host is made a link: the URL comes from outside. */
export const REPO_HOSTS = ["github.com"];
export const safeHttps = (url: string | undefined, hosts: readonly string[] = REPO_HOSTS): string | undefined => {
  try {
    const u = new URL(url ?? "");
    return u.protocol === "https:" && !u.username && !u.password && hosts.includes(u.hostname.toLowerCase()) ? u.href : undefined;
  } catch {
    return undefined;
  }
};

/**
 * The live steps of an answer (KIN-543, fed from the tool-call stream of KIN-540: merged by id, `capped` when the server
 * left some out): one folded row that names how many calls ran and opens to the calls; and when the turn is over, a
 * summary card with the pull request link. Everything is the runner's untrusted text, shown as text.
 */
export function ProjectStream({ tools, capped, running, summary, hosts }: { tools: ToolCalls | undefined; capped?: boolean; running: boolean; summary?: StreamSummary; hosts?: readonly string[] }) {
  const { t } = useTranslation();
  const n = tools?.calls.length ?? 0;
  const pr = safeHttps(summary?.prUrl, hosts);
  return (
    <div className="stack">
      {n > 0 && (
        <ActivityFold kind="step" title={t("projectChat.stream.steps", { count: n })} status={running ? "running" : "done"} defaultOpen={running}>
          <ToolCallList tools={tools} />
          {capped && <p className="muted small">{t("projectChat.stream.capped")}</p>}
        </ActivityFold>
      )}
      {summary && (
        <Card title={t("projectChat.stream.summary")} headingLevel={3} className="project-stream-summary">
          <p className="project-chat-text">{summary.text}</p>
          {pr ? <p><ExternalLink href={pr}>{t("projectChat.stream.pr")}</ExternalLink></p> : summary.prUrl && <p className="project-chat-text small">{summary.prUrl}</p>}
        </Card>
      )}
    </div>
  );
}
