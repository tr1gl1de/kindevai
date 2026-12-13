import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";

export interface Part {
  name: "decisions" | "blockers" | "failures";
  query: { isError: boolean; error: unknown; refetch: () => unknown };
}

/** Says which part of the list did not load: an incomplete list must not read as "nothing waits for you". */
export function Incomplete({ parts }: { parts: Part[] }) {
  const { t } = useTranslation();
  const failed = parts.filter((p) => p.query.isError);
  if (failed.length === 0) return null;
  return (
    <div className="warning">
      <p role="alert">
        {t("inbox.incomplete", { parts: failed.map((p) => t(`inbox.${p.name}`)).join(", "), error: errorMessage(t, failed[0]!.query.error) })}
      </p>
      <Button size="sm" onClick={() => failed.forEach((p) => void p.query.refetch())}>
        {t("app.retry")}
      </Button>
    </div>
  );
}
