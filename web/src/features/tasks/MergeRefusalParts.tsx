import { useTranslation } from "react-i18next";
import { ExternalLink } from "../../ui/ExternalLink";
import type { MergeRefusal } from "./mergeRefusal";
import { mergeRefusalWords } from "./mergeRefusal";
import "./mergeRefusal.css";

/** KIN-528: the files in conflict, plain text. Spans only: it stands in the header's status line too. */
export function ConflictFiles({ refusal }: { refusal: MergeRefusal }) {
  const { t } = useTranslation();
  const { files, more } = mergeRefusalWords(t, refusal);
  if (files.length === 0) return null;
  return (
    <span className="failure-fact small merge-files">
      {t("mergeRefusal.files")}{" "}
      {files.map((f) => <code key={f}>{f}</code>)}
      {more > 0 && <span className="muted">{t("mergeRefusal.moreFiles", { n: more })}</span>}
    </span>
  );
}

/** The way to where most causes are lifted; nothing without an address the server gave. */
export function PullRequestLink({ refusal }: { refusal: MergeRefusal }) {
  const { t } = useTranslation();
  if (!refusal.pr.url) return null;
  return (
    <span className="failure-fact merge-link">
      <ExternalLink href={refusal.pr.url} className="tap-link">{t("mergeRefusal.openPR")}</ExternalLink>
    </span>
  );
}
