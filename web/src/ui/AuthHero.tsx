import { useTranslation } from "react-i18next";
import { ToneIcon } from "./Badge";
import { PageHeading } from "./feedback";
import { Kibi } from "./Kibi";

/**
 * What stands above an auth or system screen's title: Kibi on a benign screen, a danger mark when the screen reports a
 * failure (Kibi never appears on errors, brandbook §05), or nothing when an ErrorState card below carries the error.
 */
export type AuthMark = "kibi" | "error" | "none";

/**
 * The centred head of every auth and system screen (KIN-151 sign-in, KIN-187 the rest): the mark, the page heading
 * (focused on arrival) and the brand tagline.
 */
export function AuthHero({ title, mark = "kibi" }: { title: string; mark?: AuthMark }) {
  const { t } = useTranslation();
  return (
    <div className="auth-hero">
      {mark === "kibi" && <Kibi mood="idle" />}
      {mark === "error" && (
        <span className="auth-mark-error">
          <ToneIcon tone="danger" className="auth-mark-icon" size={32} />
        </span>
      )}
      <PageHeading icon={null}>{title}</PageHeading>
      <p className="auth-tagline">{t("login.tagline")}</p>
    </div>
  );
}
