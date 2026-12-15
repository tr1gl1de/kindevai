// @vitest-environment node
// KIN-383: Chrome fills the panel's password into any type="password" field of the site, autocomplete="off" or not, and
// offers to save what is typed there as the account's password. So only the account's own password may have that type.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const src = fileURLToPath(new URL("../", import.meta.url));
const read = (f: string) => readFileSync(join(src, f), "utf8");
const sources = readdirSync(src, { recursive: true, encoding: "utf8" })
  .map((f) => f.replaceAll("\\", "/"))
  .filter((f) => /\.tsx?$/.test(f) && !/\.(test|d)\.tsx?$/.test(f) && !f.startsWith("test/"));
const using = (code: RegExp) => sources.filter((f) => code.test(read(f))).sort();

/** The forms that ask for the password of a Kindevai account. Any other secret uses ui/SecretField. */
const ACCOUNT_FORMS = [
  "features/identity/AcceptInvitePage.tsx",
  "features/identity/ChangePasswordForm.tsx",
  "features/identity/LoginPage.tsx",
  "features/identity/RecoverPage.tsx",
  "features/identity/SecurityPage.tsx",
  "features/identity/SetupWizard.tsx",
  "features/identity/StepUpDialog.tsx",
  "features/telegram/TelegramWebLoginPage.tsx",
];

describe("password fields", () => {
  it("has type=password in ui/Field alone, as PasswordField", () => {
    expect(using(/\btype\s*[=:][^,;>\n]*["'`]password["'`]/)).toEqual(["ui/Field.tsx"]);
  });

  it("asks for the account's password in the account's forms only", () => {
    expect(using(/<PasswordField\b/)).toEqual(ACCOUNT_FORMS);
  });

  it("names the account in each of them, so a password manager knows which one to fill or update", () => {
    expect(ACCOUNT_FORMS.filter((f) => !/<AccountName\b|autoComplete="username"/.test(read(f)))).toEqual([]);
  });
});
