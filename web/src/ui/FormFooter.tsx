import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { useUnsavedChanges } from "./unsaved";

/**
 * The one submit of a form (KIN-160) with its dirty state: the button turns Honey (primary) only while the form holds
 * changes, so a page of settings shows at most the action that is pending; "Unsaved changes" says so in text, and the
 * surrounding UnsavedChangesGuard asks before those changes are lost. `sticky` keeps it in view on a long form.
 */
export function FormFooter({
  dirty,
  saving,
  label,
  sticky,
  track = true,
  children,
}: {
  dirty: boolean;
  saving: boolean;
  label: string;
  sticky?: boolean;
  /**
   * false for a form that adds something (Add member): its submit still turns primary once something is entered,
   * but there are no "unsaved changes" to report or guard.
   */
  track?: boolean;
  /** Further, quieter actions after the submit (e.g. Cancel). */
  children?: ReactNode;
}) {
  const { t } = useTranslation();
  useUnsavedChanges(track && dirty);
  return (
    <div className={["form-actions", "form-footer", sticky ? "sticky" : null].filter(Boolean).join(" ")}>
      <Button type="submit" variant={dirty ? "primary" : "secondary"} loading={saving} loadingText={t("form.submitting")}>
        {label}
      </Button>
      {children}
      {track && dirty && (
        <span className="form-dirty">
          <span className="dirty-dot" aria-hidden="true" />
          {t("unsaved.label")}
        </span>
      )}
    </div>
  );
}
