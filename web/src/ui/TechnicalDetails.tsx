import { useTranslation } from "react-i18next";
import { CliText } from "./CliText";
import { Disclosure } from "./Disclosure";

/**
 * What the platform or another program says about a problem, for whoever looks into it (KIN-351). Folded: the sentence
 * before it says in plain words what happened and what to do (NN/g, error messages). English in every language of the
 * interface, so it says so (WCAG 3.1.2). Untrusted: text only.
 */
export function TechnicalDetails({ children }: { children: string }) {
  const { t, i18n } = useTranslation();
  return (
    <Disclosure variant="technical" className="technical-details" title={t("ui.technicalDetails")}>
      <p className="muted small" lang={i18n.language === "en" ? undefined : "en"}>
        <CliText>{children}</CliText>
      </p>
    </Disclosure>
  );
}
