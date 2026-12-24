import { useEffect, useId, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import { CopyButton } from "../../ui/CopyButton";
import { holdersOf, keepFocus } from "../machines/show";
import { useLeftDrafts } from "./useLeftDrafts";
import "./request.css";

/**
 * KIN-609: words whose field is gone, as they were typed (plain text): to copy or to delete. `except`: the place of the
 * field that is on the screen. `sent`: what the server has, which needs no offering. `why`: what to say of them, where it
 * is not known that they never arrived.
 */
export function LeftDrafts({ under, except, sent, why }: { under: string; except?: string; sent?: string; why?: string }) {
  const left = useLeftDrafts(under).filter((d) => d.place !== except && d.text.trim() !== sent?.trim());
  return left.map((d) => <Left key={d.place} text={d.text} why={why} forget={d.forget} />);
}

function Left({ text, why, forget }: { text: string; why?: string; forget: () => void }) {
  const { t } = useTranslation();
  const id = useId();
  // The deleted draft takes its buttons along, at times with the card around it: the focus is handed on once they are gone.
  const around = useRef<HTMLElement[]>(undefined);
  useEffect(() => () => {
    if (around.current) keepFocus(undefined, around.current);
  }, []);
  return (
    <section aria-label={t("request.draftLeftTitle")} className="draft-left">
      <p className="small draft-left-why">{why ?? t("request.draftLeft")}</p>
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- it scrolls, so it is reached by keyboard */}
      <p id={id} className="draft-left-text" tabIndex={0}>{text}</p>
      <div className="row">
        <CopyButton text={text} size="sm" describedBy={id} failedHint={t("request.draftCopyFailed")} />
        <Button size="sm" variant="ghost" aria-label={t("request.draftDeleteLabel")} onClick={({ currentTarget }) => {
          around.current = holdersOf(currentTarget.closest("section")!);
          forget();
        }}>
          {t("request.draftDelete")}
        </Button>
      </div>
    </section>
  );
}
