import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { RiskRule } from "../../api/types";
import { ToneIcon } from "../../ui/Badge";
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
  const loses = mayStopWaiting(changes);
  // What goes comes first: it is what the Owner has to notice. The rest only adds, or changes how a change is approved.
  const gone = changes.filter((c) => c.removed.length > 0 || (c.waited && !c.waits));
  const rest = changes.filter((c) => c.added.length > 0 || c.confirmation || (!c.waited && c.waits));
  const goneList = gone.length > 0 && (
    <ul className="policy-changes" aria-labelledby={`${id}-gone`}>
      {gone.map((c) => (
        <Category key={c.category} name={c.category}>
          {c.waited && !c.waits && <State change={c} />}
          <Paths label={t("riskPolicy.resetRemoved")} paths={c.removed} />
        </Category>
      ))}
    </ul>
  );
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
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrollable text must be reachable by keyboard (WCAG 2.1.1) */}
      <section className="stack" tabIndex={0} aria-label={t("riskPolicy.resetChanges")}>
        {unsaved && (
          <Warning>
            <p>{t("riskPolicy.resetUnsaved")}</p>
          </Warning>
        )}
        {changes.length === 0 ? (
          <p>{t("riskPolicy.resetSame")}</p>
        ) : loses ? (
          <Warning>
            <p id={`${id}-gone`}>
              <strong>{t("riskPolicy.resetLoses")}</strong>
            </p>
            {goneList}
          </Warning>
        ) : (
          <>
            <p id={`${id}-gone`}>{t("riskPolicy.resetKeeps")}</p>
            {goneList}
          </>
        )}
        {rest.length > 0 && (
          <>
            <p id={`${id}-rest`}>
              <strong>{t("riskPolicy.resetElse")}</strong>
            </p>
            <ul className="policy-changes" aria-labelledby={`${id}-rest`}>
              {rest.map((c) => (
                <Category key={c.category} name={c.category}>
                  {!c.waited && c.waits && <State change={c} />}
                  {c.confirmation && <p>{t(`riskPolicy.resetConfirm_${c.confirmation}`)}</p>}
                  <Paths label={t("riskPolicy.resetAdded")} paths={c.added} />
                </Category>
              ))}
            </ul>
          </>
        )}
        <p className="muted small">{t("riskPolicy.resetOpen")}</p>
      </section>
    </ConfirmDialog>
  );
}

/** The app's warning notice: its ground and its icon. */
function Warning({ children }: { children: ReactNode }) {
  return (
    <div className="policy-notice warn-surface">
      <ToneIcon tone="warning" className="policy-notice-icon" />
      <div>{children}</div>
    </div>
  );
}

function Category({ name, children }: { name: RuleChange["category"]; children: ReactNode }) {
  const { t } = useTranslation();
  return (
    <li>
      <p>
        <strong>{t(`approvals.category_${name}`)}</strong>
      </p>
      {children}
    </li>
  );
}

function State({ change: c }: { change: RuleChange }) {
  const { t } = useTranslation();
  const state = (waits: boolean) => t(waits ? "riskPolicy.waits" : "riskPolicy.passes");
  return (
    <p>
      {state(c.waited)} → {state(c.waits)}
    </p>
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
