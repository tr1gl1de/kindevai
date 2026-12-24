import { useTranslation } from "react-i18next";
import type { DocsDecision, Publication } from "../../api/types";
import { Badge } from "../../ui/Badge";

const knownErrors = ["conflict", "unauthorized", "not_configured", "not_found", "other_project", "invalid_section", "dead", "unsent"] as const;
type KnownError = (typeof knownErrors)[number];
const isKnown = (code: string): code is KnownError => (knownErrors as readonly string[]).includes(code);

/** The task's YouTrack write-back (KIN-38) as a details row: awaiting publication, failed, or published. */
export function PublicationStatus({ p }: { p: Publication }) {
  const { t } = useTranslation();
  const superseded = p.superseded ?? 0;
  if (p.pending + p.failed + p.published + superseded === 0) return null;
  const code = p.lastError ?? "";
  let error = "";
  if (code) error = isKnown(code) ? t(`tasks.publicationError_${code}`) : t("tasks.publicationErrorOther", { code });
  return (
    <>
      <dt>{t("tasks.publicationTitle")}</dt>
      <dd>
        {p.failed > 0 && <Badge tone="danger">{t("tasks.publicationFailed", { n: p.failed })}</Badge>}
        {p.pending > 0 && (
          <>
            {p.failed > 0 && " "}
            <Badge tone="info">{t("tasks.publicationPending", { n: p.pending })}</Badge>
          </>
        )}
        {p.failed + p.pending === 0 && <Badge tone="success">{t("tasks.publicationDone")}</Badge>}
        {error && <span className="muted"> — {error}</span>}
        {superseded > 0 && <span className="muted"> · {t("tasks.publicationSuperseded", { n: superseded })}</span>}
      </dd>
    </>
  );
}

/** The documentation decision of the latest completed run (KIN-38). */
export function DocsSection({ d }: { d: DocsDecision }) {
  const { t } = useTranslation();
  return (
    <section aria-labelledby="task-docs" className="section">
      <h2 id="task-docs">{t("tasks.docsTitle")}</h2>
      <div className="card">
        {d.status === "updated" && (
          <>
            <p>{t("tasks.docs_updated")}</p>
            <ul>
              {d.articles.map((a) => (
                <li key={`${a.article} ${a.section}`}>
                  <code>{a.article}</code> — {a.section}
                </li>
              ))}
            </ul>
          </>
        )}
        {d.status === "not_applicable" && <p>{t("tasks.docs_not_applicable", { reason: d.reason ?? "" })}</p>}
        {d.status === "unstated" && <p>{t("tasks.docs_unstated")}</p>}
        {d.rejected.length > 0 && <p className="muted">{t("tasks.docsRejected", { ids: d.rejected.join(", ") })}</p>}
      </div>
    </section>
  );
}
