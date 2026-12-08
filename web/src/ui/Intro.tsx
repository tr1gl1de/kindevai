import { useTranslation } from "react-i18next";

/**
 * A section's help text (KIN-165, brand tone of voice): one short sentence, with any further detail folded behind
 * "Learn more" so the page leads with what matters.
 */
export function Intro({ text, more, tone = "muted" }: { text: string; more?: string; tone?: "muted" | "plain" }) {
  const { t } = useTranslation();
  return (
    <>
      <p className={tone === "muted" ? "muted" : undefined}>{text}</p>
      {more && (
        <details className="learn-more">
          <summary>{t("ui.learnMore")}</summary>
          <p className="muted">{more}</p>
        </details>
      )}
    </>
  );
}
