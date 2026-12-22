import { useTranslation } from "react-i18next";
import { Badge } from "../../ui/Badge";
import { Disclosure } from "../../ui/Disclosure";

/**
 * Files and folders, never shortened: this is what an approval allows. `isNew` marks what the last revision did not have.
 * Folded under their count (owner, 15.12.2026: no code, file names at most as a folded list with a count); what is new
 * is counted on the fold too, so it is not missed.
 */
export function Paths({ paths, label, isNew }: { paths: string[]; label?: string; isNew?: (path: string) => boolean }) {
  const { t } = useTranslation();
  if (paths.length === 0) return null;
  if (paths.length === 1 && paths[0] === ".") {
    return (
      <p>
        <strong>{t("approvals.wholeRepository")}</strong>
        {isNew?.(".") && <> <Badge tone="info">{t("approvals.newPath")}</Badge></>}
      </p>
    );
  }
  const fresh = isNew ? paths.filter(isNew).length : 0;
  return (
    <Disclosure className="paths-fold" title={t("approvals.pathsCount", { count: paths.length })}
      meta={fresh > 0 && <Badge tone="info">{t("approvals.newPaths", { count: fresh })}</Badge>}>
      <List paths={paths} label={label} isNew={isNew} />
    </Disclosure>
  );
}

function List({ paths, label, isNew }: { paths: string[]; label?: string; isNew?: (path: string) => boolean }) {
  const { t } = useTranslation();
  return (
    <ul className="paths" aria-label={label}>
      {paths.map((p) => (
        // "." is the whole repository, which a dot does not tell anyone.
        <li key={p}>
          {p === "." ? <strong>{t("approvals.wholeRepository")}</strong> : <code>{p}</code>}
          {isNew?.(p) && <> <Badge tone="info">{t("approvals.newPath")}</Badge></>}
        </li>
      ))}
    </ul>
  );
}
