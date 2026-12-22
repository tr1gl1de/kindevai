import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import type { PullRequest, TaskDetail } from "../../api/types";
import { ExternalLink } from "../../ui/ExternalLink";
import { mergeRefusalOf } from "./mergeRefusal";
import { MergeTogether } from "./MergeTogether";
import { taskCIHash } from "./PullRequestsSection";
import { PrBadges } from "./workBadges";
import "./tasks.css";

/**
 * The change on GitHub, in words (KIN-399): each pull request as a link with its CI and merge marks, whether all of them
 * merge together; no branches, commits or GitHub's own sentences. A CI blocker's link (#ci) lands here. A pull request
 * the merge card shows is not listed again unless it has something the card does not say (KIN-563).
 */
export function DeskPullRequests({ d, prs, carded }: { d: TaskDetail; prs: PullRequest[]; carded: ReadonlySet<string> }) {
  const { t } = useTranslation();
  const heading = useRef<HTMLHeadingElement>(null);
  const toCI = useLocation().hash === taskCIHash && prs.length > 0;
  const rows = prs.filter((p) => !carded.has(`${p.repository}#${p.number}`) || p.merge || p.mergeWaitsForOthers || toCI);
  useEffect(() => {
    if (!toCI) return;
    heading.current?.scrollIntoView?.({ block: "start" });
    heading.current?.focus({ preventScroll: true });
  }, [toCI]);
  // KIN-528: a refused merge is told above with its own link to GitHub: the row keeps only what that does not say.
  const refused = mergeRefusalOf(d)?.pr;
  // The status line already says which round of fixes runs (KIN-277).
  const fixing = d.task.state === "RUNNING" || d.task.state === "VERIFYING" ? prs.find((p) => p.state === "open" && p.ci === "failed") : undefined;
  if (rows.length === 0) return null;
  return (
    <section id={taskCIHash.slice(1)} aria-labelledby="desk-prs" className="desk-prs">
      <h2 id="desk-prs" ref={heading} tabIndex={-1}>{t("tasks.prsTitle")}</h2>
      <MergeTogether prs={prs} />
      <ul className="plain-list">
        {rows.map((p) => {
          const told = !!refused?.url && refused.repository === p.repository && refused.branch === p.branch;
          const name = t("tasks.prLink", { repository: p.repository, n: p.number ?? 0 });
          return (
            <li key={`${p.repository} ${p.branch}`} className="row">
              {p.url && p.number && !told ? <ExternalLink href={p.url} className="touch-link">{name}</ExternalLink>
                : <strong>{p.number ? name : p.repository}</strong>}
              <PrBadges p={told ? { ...p, merge: undefined } : p} />
              {p.state === "open" && (p.ciRound ?? 0) > 0 && p !== fixing && <span className="muted">{t("tasks.ciRound", { n: p.ciRound ?? 0, max: p.ciMaxRounds ?? 0 })}</span>}
              {p.mergeWaitsForOthers && <span className="muted">{t("tasks.mergeWaitsForOthers")}</span>}
            </li>
          );
        })}
      </ul>
    </section>
  );
}
