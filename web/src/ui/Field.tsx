import { useEffect, useId, useState, type InputHTMLAttributes, type ReactNode, type Ref, type SelectHTMLAttributes, type TextareaHTMLAttributes } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { Input, Select, TextArea } from "./Input";
import { FieldError } from "./FieldError";

interface Common {
  label: string;
  hint?: string;
  error?: string;
  /** Keep the hint visible next to an error (e.g. where to find a token). */
  keepHint?: boolean;
  /** Width cap (KIN-156): short (numbers, codes), medium (default), long (text areas), full (URLs, keys). */
  measure?: Measure;
}

export type Measure = "short" | "medium" | "long" | "full";

/** The label above a control, its hint and inline error under it, wired to aria-describedby / aria-invalid. */
export function Field({ label, hint: rawHint, error, keepHint, measure = "medium", id, children }: Omit<Common, "hint"> & {
  hint?: ReactNode;
  id?: string;
  children: (control: { id: string; invalid: boolean; "aria-describedby"?: string }) => ReactNode;
}) {
  const auto = useId();
  const fid = id ?? auto;
  // While an error is shown it carries the guidance, so the hint is hidden unless it helps fix the error.
  const hint = error && !keepHint ? undefined : rawHint;
  return (
    <div className={`field field-${measure}`}>
      <label htmlFor={fid}>{label}</label>
      {children({
        id: fid,
        invalid: !!error,
        "aria-describedby": [error && `${fid}-error`, hint && `${fid}-hint`].filter(Boolean).join(" ") || undefined,
      })}
      {error && (
        <FieldError id={`${fid}-error`}>
          {error}
        </FieldError>
      )}
      {hint && (
        <p id={`${fid}-hint`} className="field-hint">
          {hint}
        </p>
      )}
    </div>
  );
}

/** What a text field may hold; never a password. */
export type TextType = "text" | "search" | "url" | "email" | "tel" | "number" | "date" | "time" | "datetime-local" | "month" | "color";
type InputProps = Common & InputHTMLAttributes<HTMLInputElement> & { ref?: Ref<HTMLInputElement> };

function AnyField({ label, hint, error, keepHint, measure, id, ...input }: InputProps) {
  return <Field {...{ label, hint, error, keepHint, measure, id }}>{(c) => <Input {...c} {...input} />}</Field>;
}

/**
 * Labelled input. A secret is never type="password" here: browsers fill the saved password into every field of that
 * type, whatever its autocomplete says. Use PasswordField for the account's password, ui/SecretField for the rest.
 */
export const TextField: (p: Omit<InputProps, "type"> & { type?: TextType }) => ReactNode = AnyField;

/**
 * The password of a Kindevai account, and nothing else (KIN-383). Its form names the account too. `id` and `name` stay
 * the same between visits, so that password managers recognise the field.
 */
export function PasswordField({ label, hint, error, keepHint, measure, id, ref, ...input }: Omit<InputProps, "type"> & {
  id: string;
  name: string;
  autoComplete: "current-password" | "new-password";
}) {
  const { t } = useTranslation();
  const [shown, setShown] = useState(false);
  const [control, setControl] = useState<HTMLInputElement | null>(null);
  const form = control?.form;
  // A submit hides the password again (KIN-357): the next look at it is a deliberate one. Follows the form if it changes.
  useEffect(() => {
    const hide = () => setShown(false);
    form?.addEventListener("submit", hide);
    return () => form?.removeEventListener("submit", hide);
  }, [form]);
  const attach = (el: HTMLInputElement | null) => {
    setControl(el);
    if (typeof ref === "function") ref(el);
    else if (ref) ref.current = el;
  };
  return (
    <Field {...{ label, hint, error, keepHint, measure, id }}>
      {(c) => (
        <div className="secret-input">
          <Input {...c} {...input} ref={attach} type={shown ? "text" : "password"} />
          <Button variant="ghost" aria-pressed={shown} aria-controls={c.id} onClick={() => setShown(!shown)}>
            {t(shown ? "ui.hidePassword" : "ui.showPassword")}
          </Button>
        </div>
      )}
    </Field>
  );
}

/** Labelled select; its hint stays beside an error. */
export function SelectField({ label, hint, error, measure, id, ...select }: Common & SelectHTMLAttributes<HTMLSelectElement> & { children: ReactNode; ref?: Ref<HTMLSelectElement> }) {
  return <Field {...{ label, hint, error, measure, id }} keepHint>{(c) => <Select {...c} {...select} />}</Field>;
}

/** Labelled multi-line input (e.g. a PEM key). */
export function TextAreaField({ label, hint, error, keepHint, measure = "long", id, ...area }: Omit<Common, "hint"> & { hint?: ReactNode } & TextareaHTMLAttributes<HTMLTextAreaElement> & { ref?: Ref<HTMLTextAreaElement> }) {
  return <Field {...{ label, hint, error, keepHint, measure, id }}>{(c) => <TextArea {...c} {...area} />}</Field>;
}
