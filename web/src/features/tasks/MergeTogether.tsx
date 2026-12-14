import { useTranslation } from "react-i18next";
import type { PullRequest } from "../../api/types";

const name = (p: PullRequest) => (p.number ? `${p.repository}#${p.number}` : p.repository);

/**
 * How far the merge of a task over several repositories is (KIN-327). GitHub has no merge of several repositories at once:
 * before the first one everything waits for everything, and if a later one fails, this says what is merged, what is not and
 * what a person can do.
 */
export function MergeTogether({ prs }: { prs: PullRequest[] }) {
  const { t } = useTranslation();
  const run = prs.filter((p) => p.current);
  if (new Set(run.map((p) => p.repository)).size < 2) return null;
  const merged = run.filter((p) => p.merge === "merged");
  const left = run.filter((p) => p.merge !== "merged");
  if (left.length === 0) return null;
  if (merged.length === 0) return <p className="muted">{t("tasks.togetherRule")}</p>;
  const refused = left.some((p) => p.merge === "failed");
  const red = left.some((p) => p.ci === "failed");
  if (!refused && !red) return <p className="muted">{t("tasks.togetherGoing", { merged: merged.map(name).join(", "), left: left.map(name).join(", ") })}</p>;
  return (
    <section className="card warn merge-partly" aria-labelledby="merge-partly">
      <h3 id="merge-partly">{t("tasks.partlyTitle", { merged: merged.length, total: run.length })}</h3>
      <dl className="details">
        <dt>{t("tasks.partlyMerged")}</dt>
        <dd>{merged.map(name).join(", ")}</dd>
        <dt>{t("tasks.partlyLeft")}</dt>
        <dd>{left.map(name).join(", ")}</dd>
      </dl>
      <p>{t("tasks.partlyWhat")}</p>
      <ul>
        {red && <li>{t("tasks.partlyRed")}</li>}
        {refused && <li>{t("tasks.partlyRetry")}</li>}
        {refused && <li>{t("tasks.partlyByHand")}</li>}
        <li>{t("tasks.partlyRevert")}</li>
      </ul>
    </section>
  );
}
