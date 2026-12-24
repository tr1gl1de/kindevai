import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import type { PullRequest } from "../../api/types";
import { MergeTogether } from "./MergeTogether";
import { noChecks, PrBadges } from "./workBadges";
import { ExternalLink } from "../../ui/ExternalLink";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { mergeRefusalWords } from "./mergeRefusal";

/** Where the CI blockers link to (KIN-244: /tasks/<id>#ci). */
export const taskCIHash = "#ci";

/**
 * The task's change set (KIN-36): each published branch and its pull request into the integration branch, with CI
 * on its head, the CI fix rounds and the merge (KIN-37).
 */
export function PullRequestsSection({ prs }: { prs: PullRequest[] }) {
  const { t } = useTranslation();
  // A blocker's link (/tasks/<id>#ci) opens the page here: scroll to the pull requests and focus their heading, once.
  const heading = useRef<HTMLHeadingElement>(null);
  const toCI = useLocation().hash === taskCIHash && prs.length > 0;
  useEffect(() => {
    if (!toCI) return;
    heading.current?.scrollIntoView?.({ block: "start" });
    heading.current?.focus({ preventScroll: true });
  }, [toCI]);
  if (prs.length === 0) return null;
  return (
    <section id={taskCIHash.slice(1)} aria-labelledby="task-prs" className="section">
      <h2 id="task-prs" ref={heading} tabIndex={-1}>{t("tasks.prsTitle")}</h2>
      <MergeTogether prs={prs} />
      <ul className="card-list card-rows">
        {prs.map((p) => (
          <li key={`${p.repository} ${p.branch}`} className="card pr-card">
            <p>
              {p.state === "open" && p.url ? (
                <ExternalLink href={p.url}>
                  {t("tasks.prLink", { repository: p.repository, n: p.number ?? 0 })}
                </ExternalLink>
              ) : (
                <code>{p.repository}</code>
              )}{" "}
              <PrBadges p={p} />
              {p.state === "open" && (p.ciRound ?? 0) > 0 && <> · {t("tasks.ciRound", { n: p.ciRound ?? 0, max: p.ciMaxRounds ?? 0 })}</>}
            </p>
            <p className="muted">
              {t("tasks.prBranch", { branch: p.branch, base: p.base || "…", head: p.headSha.slice(0, 10) })}
            </p>
            {p.state === "opening" && <p className="muted">{t("tasks.prOpening")}</p>}
            {p.state === "failed" && <p>{t("tasks.prFailed", { error: p.error ?? "" })}</p>}
            {noChecks(p) &&
              (p.ciWaived ? (
                <p className="muted">{t(p.ciWaivedReason === "no_ci_checks" ? "tasks.ciWaivedNoChecks" : "tasks.ciWaived")}</p>
              ) : (
                <p className="muted">
                  {t("tasks.ciNoChecks", { minutes: p.ciNoChecksBlockMinutes ?? 0, merge: p.ciNoChecksMergeMinutes ?? 0 })}
                </p>
              ))}
            {p.ci === "failed" && p.ciDetail && <p className="muted">{p.ciDetail}</p>}
            {p.merge === "merged" && p.mergeSha && (
              <p className="muted">{t("tasks.mergedAs", { base: p.base ?? "", sha: p.mergeSha.slice(0, 10) })}</p>
            )}
            {p.merge === "merged" && p.mergedHead && (
              <p>{t("tasks.mergedUnchecked", { merged: p.mergedHead.slice(0, 10), checked: p.headSha.slice(0, 10) })}</p>
            )}
            {p.mergeWaitsForOthers ? (
              <p>{t("tasks.mergeWaitsForOthers")}</p>
            ) : (
              p.merge === "failed" && p.mergeCause ? (
                // KIN-528: the cause in words; GitHub's sentence is folded.
                <>
                  <p>{mergeRefusalWords(t, { pr: p, cause: p.mergeCause, several: false }).happened}</p>
                  {p.mergeError && <TechnicalDetails>{p.mergeError}</TechnicalDetails>}
                </>
              ) : (p.merge === "waiting" || p.merge === "failed") && p.mergeError && <p>{p.mergeError}</p>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
