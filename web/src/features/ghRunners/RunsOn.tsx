import { useTranslation } from "react-i18next";
import { CopyButton } from "../../ui/CopyButton";

/** The line a workflow job picks these runners with, and a way to copy it. */
export function RunsOn({ labels }: { labels: string[] }) {
  const { t } = useTranslation();
  const line = `runs-on: [${labels.join(", ")}]`;
  return (
    <div className="gh-snippet">
      <p className="muted small">{t("ghDeploy.runsOnHint")}</p>
      <pre>
        <code>{line}</code>
      </pre>
      <CopyButton text={line} label={t("ghDeploy.copyRunsOn")} failedHint={t("ghDeploy.copyFailed")} />
    </div>
  );
}
