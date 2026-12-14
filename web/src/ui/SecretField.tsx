import { useState, type InputHTMLAttributes, type Ref } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { Field, type Measure } from "./Field";
import { Input } from "./Input";

/**
 * A secret that is not the account's password (KIN-383): a token, a webhook secret, a password of another system.
 * Browsers ignore autocomplete="off" on a password field and fill the panel's password there, which a save would send
 * to YouTrack, Telegram or a server. So this is a text field that the style sheet masks; the attributes tell
 * 1Password, Bitwarden, LastPass and Dashlane to leave it alone.
 * Show / Hide as in https://design-system.service.gov.uk/components/password-input/.
 */
export function SecretField({ label, hint, error, keepHint, measure, id, revealed = false, ...input }: {
  label: string;
  hint?: string;
  error?: string;
  keepHint?: boolean;
  measure?: Measure;
  /** Shown until the person hides it: a value made here, to be copied. */
  revealed?: boolean;
  ref?: Ref<HTMLInputElement>;
} & Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "className" | "autoComplete">) {
  const { t } = useTranslation();
  const [choice, setChoice] = useState<boolean>();
  const shown = choice ?? revealed;
  return (
    <Field {...{ label, hint, error, keepHint, measure, id }}>
      {(c) => (
        <div className="secret-input">
          <Input
            {...c}
            {...input}
            type="text"
            className={shown ? undefined : "masked"}
            autoComplete="off"
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            data-1p-ignore="true"
            data-bwignore="true"
            data-lpignore="true"
            data-form-type="other"
          />
          <Button aria-label={t(shown ? "ui.hideNamed" : "ui.showNamed", { name: label })} aria-controls={c.id} onClick={() => setChoice(!shown)}>
            {t(shown ? "ui.hide" : "ui.show")}
          </Button>
        </div>
      )}
    </Field>
  );
}
