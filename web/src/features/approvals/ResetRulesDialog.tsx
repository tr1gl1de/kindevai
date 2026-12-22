import { useId } from "react";
import { useTranslation } from "react-i18next";
import type { RiskRule } from "../../api/types";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { mayStopWaiting, resetChanges, type RuleChange } from "./risk";

/** Asks before the project's own rules are dropped (KIN-597): what changes, what stops waiting, what is under way. */
export function ResetRulesDialog({ rules, defaults, unsaved, busy, onConfirm, onCancel }: {
  /** The saved rules the reset replaces, and the ones it brings. */
  rules: RiskRule[];
  defaults: RiskRule[];
  /** The dialog behind holds a draft that the reset would drop. */
  unsaved: boolean;
  busy: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const { t } = useTranslation();
  const id = useId();
  const changes = resetChanges(rules, defaults);
  return (
    <ConfirmDialog
      title={t("riskPolicy.resetTitle")}
      text={t("riskPolicy.resetText")}
      confirmLabel={t("riskPolicy.reset")}
      cancelLabel={t("unsaved.cancel")}
      busy={busy}
      onConfirm={onConfirm}
      onCancel={onCancel}
    >
      {/* The text scrolls on a phone and has no control of its own: it takes the focus, so a keyboard can read it all. */}
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrollable text must be reachable by keyboard (WCAG 2.1.1) */}
      <section className="stack" tabIndex={0} aria-label={t("riskPolicy.resetChanges")}>
        {unsaved && <p className="warning">{t("riskPolicy.resetUnsaved")}</p>}
        {changes.length === 0 ? (
          <p>{t("riskPolicy.resetSame")}</p>
        ) : (
          <>
            <p className={mayStopWaiting(changes) ? "warning" : undefined}>
              {t(mayStopWaiting(changes) ? "riskPolicy.resetLoses" : "riskPolicy.resetKeeps")}
            </p>
            <p id={id}>
              <strong>{t("riskPolicy.resetChanges")}</strong>
            </p>
            <ul className="policy-changes" aria-labelledby={id}>
              {changes.map((c) => (
                <Change key={c.category} change={c} />
              ))}
            </ul>
          </>
        )}
        <p className="muted small">{t("riskPolicy.resetOpen")}</p>
      </section>
    </ConfirmDialog>
  );
}

function Change({ change: c }: { change: RuleChange }) {
  const { t } = useTranslation();
  const state = (waits: boolean) => t(waits ? "riskPolicy.waits" : "riskPolicy.passes");
  return (
    <li>
      <p>
        <strong>{t(`approvals.category_${c.category}`)}</strong>
      </p>
      {c.waited !== c.waits && (
        <p>
          {state(c.waited)} → {state(c.waits)}
        </p>
      )}
      {c.confirmation && <p>{t(`riskPolicy.resetConfirm_${c.confirmation}`)}</p>}
      <Paths label={t("riskPolicy.resetRemoved")} paths={c.removed} />
      <Paths label={t("riskPolicy.resetAdded")} paths={c.added} />
    </li>
  );
}

function Paths({ label, paths }: { label: string; paths: string[] }) {
  if (paths.length === 0) return null;
  return (
    <div>
      <p>{label}</p>
      <ul className="policy-paths">
        {paths.map((p) => (
          <li key={p}>
            <code>{p}</code>
          </li>
        ))}
      </ul>
    </div>
  );
}
