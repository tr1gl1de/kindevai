import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import { CopyButton } from "../../ui/CopyButton";
import { useLeftDrafts } from "./useLeftDrafts";
import "./request.css";

/**
 * KIN-609: words whose field is gone, as they were typed (plain text): to copy or to delete. `except`: the place of the
 * field that is on the screen. `sent`: what the server has, which needs no offering.
 */
export function LeftDrafts({ under, except, sent }: { under: string; except?: string; sent?: string }) {
  const left = useLeftDrafts(under).filter((d) => d.place !== except && d.text.trim() !== sent?.trim());
  return left.map((d) => <Left key={d.place} text={d.text} forget={d.forget} />);
}

function Left({ text, forget }: { text: string; forget: () => void }) {
  const { t } = useTranslation();
  const id = useId();
  return (
    <section aria-label={t("request.draftLeftTitle")} className="draft-left">
      <p className="small draft-left-why">{t("request.draftLeft")}</p>
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- it scrolls, so it is reached by keyboard */}
      <p id={id} className="draft-left-text" tabIndex={0}>{text}</p>
      <div className="row">
        <CopyButton text={text} size="sm" describedBy={id} failedHint={t("request.draftCopyFailed")} />
        <Button size="sm" variant="ghost" aria-label={t("request.draftDeleteLabel")} onClick={forget}>
          {t("request.draftDelete")}
        </Button>
      </div>
    </section>
  );
}
