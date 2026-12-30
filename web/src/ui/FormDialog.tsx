import { useId, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { ConfirmDialog } from "./ConfirmDialog";
import { Dialog } from "./Dialog";
import { FormAlert } from "./feedback";

/**
 * A form that opens from a button (KIN-279): a page of settings shows what is set, the fields come on demand. The one
 * save button stays in view while the fields scroll, and closing asks first when something typed would be lost.
 */
export function FormDialog({ title, saveLabel, dirty, saving, error, size, actions, onSubmit, onClose, children }: {
  title: string;
  saveLabel: string;
  /** The fields hold something that is not saved. */
  dirty: boolean;
  saving: boolean;
  /** Of the whole form; a field shows its own. */
  error?: string;
  size?: "sm" | "md" | "lg";
  /** Quieter actions before Cancel, e.g. "Reset to default". */
  actions?: ReactNode;
  onSubmit: () => void;
  onClose: () => void;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const id = useId();
  const [asking, setAsking] = useState(false);
  const close = () => (dirty ? setAsking(true) : onClose());
  return (
    <>
      <Dialog
        title={title}
        size={size}
        onClose={close}
        stays={dirty}
        footer={
          <>
            {actions}
            <Button variant="ghost" onClick={close}>{t("unsaved.cancel")}</Button>
            <Button type="submit" form={id} variant="primary" loading={saving} loadingText={t("form.submitting")}>
              {saveLabel}
            </Button>
          </>
        }
      >
        <form
          id={id}
          noValidate
          aria-label={title}
          onSubmit={(e) => {
            e.preventDefault();
            e.stopPropagation(); // React passes it on to a form this dialog is rendered in
            if (!saving) onSubmit();
          }}
        >
          <FormAlert message={error} />
          {children}
        </form>
      </Dialog>
      {asking && (
        <ConfirmDialog
          title={t("unsaved.title")}
          text={t("unsaved.dialogText")}
          confirmLabel={t("unsaved.discard")}
          cancelLabel={t("unsaved.keep")}
          onCancel={() => setAsking(false)}
          onConfirm={onClose}
        />
      )}
    </>
  );
}
