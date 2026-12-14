import { useTranslation } from "react-i18next";
import { Badge } from "../../ui/Badge";

/** Files and folders, never shortened: this is what an approval allows. `isNew` marks what the last revision did not have. */
export function Paths({ paths, label, isNew }: { paths: string[]; label?: string; isNew?: (path: string) => boolean }) {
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
