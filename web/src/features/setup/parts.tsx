import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import { ExternalLink } from "../../ui/ExternalLink";
import { Spinner } from "../../ui/Spinner";
import { docsUrl } from "../runners/install";
import type { StepId } from "./steps";
import { Disclosure } from "../../ui/Disclosure";

/** "Not working?" under everything that waits: the usual causes, then the page of the docs that has the rest. */
export function Trouble({ causes, docs }: { causes: ReactNode[]; docs: string }) {
  const { t, i18n } = useTranslation();
  return (
    <Disclosure className="setup-trouble" title={t("setupGuide.trouble")}>
      <ul>
        {causes.map((cause, i) => (
          <li key={i}>{cause}</li>
        ))}
      </ul>
      <p>
        <ExternalLink className="tap-link" href={docsUrl(i18n.language, docs)}>
          {t("setupGuide.troubleDocs")}
        </ExternalLink>
      </p>
    </Disclosure>
  );
}

/** What has to come first, with the way there: a step opened too early is not a dead end. */
export function First({ step, children, onOpen }: { step: StepId; children: ReactNode; onOpen: (id: StepId) => void }) {
  const { t } = useTranslation();
  return (
    <div className="setup-first">
      <p>{children}</p>
      <Button onClick={() => onOpen(step)}>{t("setupGuide.openStep", { name: t(`setupGuide.step_${step}`) })}</Button>
    </div>
  );
}

/** A wait, announced, with a spinner. */
export function Waiting({ children }: { children: ReactNode }) {
  return (
    <output className="row setup-waiting">
      <Spinner />
      <span>{children}</span>
    </output>
  );
}
