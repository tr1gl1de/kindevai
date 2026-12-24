import { useTranslation } from "react-i18next";
import type { RuleFile } from "../../api/types";

/**
 * The files an attempt's AI CLI loaded as rules (KIN-437): the repository's and the runner machine's memory, rules,
 * skills, settings and MCP configuration. Paths only, with the hash in the title; the content never leaves the runner.
 */
export function RuleFiles({ files, more, hidden }: { files: RuleFile[]; more: number; hidden: number }) {
  const { t } = useTranslation();
  return (
    <>
      <ul className="plain-list rule-files" aria-label={t("tasks.ruleFiles")}>
        {files.map((f) => (
          <li key={`${f.source}:${f.path}`}>
            <span className="muted">{t(`tasks.ruleSource_${f.source}`)} · {t(`tasks.ruleKind_${f.kind}`)} · </span>
            <code title={f.sha256 ? t("tasks.ruleHash", { sha: f.sha256 }) : undefined}>{f.path}</code>
            {f.status && <span className="rule-status"> · {t(`tasks.ruleStatus_${f.status}`)}</span>}
          </li>
        ))}
      </ul>
      {more > 0 && <p className="muted">{t("tasks.ruleMore", { n: more })}</p>}
      {hidden > 0 && <p className="muted">{t("tasks.ruleHidden", { n: hidden })}</p>}
    </>
  );
}
