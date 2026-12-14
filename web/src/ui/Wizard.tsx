import { useEffect, useId, useRef, type ReactNode } from "react";

/**
 * Where a wizard is (KIN-339): its numbered steps, the done ones told in words too. On a phone they stay one row, and only
 * the current one shows its name.
 */
export function Steps<S extends string>({ label, steps, current, doneText }: {
  label: string;
  steps: readonly { id: S; label: string }[];
  current: S;
  /** Read after the name of a step that is done. */
  doneText: string;
}) {
  const at = steps.findIndex((s) => s.id === current);
  return (
    <ol className="wizard-steps" aria-label={label}>
      {steps.map((s, i) => (
        <li key={s.id} aria-current={i === at ? "step" : undefined} data-done={i < at || undefined}>
          <span className="wizard-number" aria-hidden="true">
            {i + 1}
          </span>
          <span className="wizard-name">{s.label}</span>
          {i < at && <span className="visually-hidden">{doneText}</span>}
        </li>
      ))}
    </ol>
  );
}

/** A step's panel: a region named by its heading, which takes the focus when the step opens (not on page load: `focus`). */
export function StepPanel({ title, focus = true, busy, footer, children }: {
  title: string;
  focus?: boolean;
  busy?: boolean;
  footer?: ReactNode;
  children: ReactNode;
}) {
  const id = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (focus) heading.current?.focus();
  }, [focus]);
  return (
    <section className="card wizard-panel" aria-labelledby={id} aria-busy={busy || undefined}>
      <h2 id={id} ref={heading} tabIndex={-1}>
        {title}
      </h2>
      {children}
      {footer}
    </section>
  );
}
