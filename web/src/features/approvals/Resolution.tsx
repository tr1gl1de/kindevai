import { useTranslation } from "react-i18next";
import type { Approval } from "../../api/types";
import { Disclosure } from "../../ui/Disclosure";

/**
 * A conflict resolution the agent made (KIN-389), in plain words only: what clashed, how the agent says it resolved it,
 * what was tested and reviewed. Never code: the files are a folded list of names, the agent's account is text.
 */
export function Resolution({ a }: { a: Approval }) {
  const { t } = useTranslation();
  const r = a.resolution;
  if (!r) return null;
  const tests = t(`approvals.resolutionTests_${r.tests || "not_configured"}`, { defaultValue: t("approvals.resolutionTests_not_configured") });
  return (
    <div className="approval-resolution">
      <p>{t("approvals.resolutionWhat", { repository: r.repository, count: a.paths.length })}</p>
      <p>{t("approvals.resolutionHow")}</p>
      {r.summary && <p>{t("approvals.resolutionAgentSaid", { summary: r.summary })}</p>}
      <p>
        {tests} {t(r.reviewed ? "approvals.resolutionReviewed" : "approvals.resolutionNotReviewed")}
      </p>
      {r.beyond && <p>{t("approvals.resolutionBeyond")}</p>}
      {a.paths.length > 0 && (
        <Disclosure title={t("approvals.resolutionFiles", { count: a.paths.length })}>
          <ul className="paths">
            {a.paths.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </Disclosure>
      )}
    </div>
  );
}
