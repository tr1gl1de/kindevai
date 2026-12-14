import { Input } from "../../ui/Input";
import { useMe } from "./api";

/**
 * Which account the password of this form belongs to, for password managers only (KIN-383): without it Chrome cannot
 * tell what to fill, and saves a changed password without a name. Not drawn and not read aloud; the server never reads it.
 * https://www.chromium.org/developers/design-documents/form-styles-that-chromium-understands/
 */
export function AccountName({ login }: { login?: string }) {
  const me = useMe(false).data;
  return <Input type="text" name="username" autoComplete="username" value={login ?? me?.login ?? ""} readOnly hidden />;
}

/**
 * A password being chosen (KIN-383): the server's limits (internal/identity/domain: MinPasswordLen, MaxPasswordLen) in
 * the words of password managers, so that a generated password is accepted. No maxLength: it would cut a pasted one.
 */
export const newPassword = {
  autoComplete: "new-password",
  minLength: 12,
  passwordrules: "minlength: 12; maxlength: 256;",
} as const;
