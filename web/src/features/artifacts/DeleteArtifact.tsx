import { useCallback, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Artifact } from "../../api/types";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { errorMessage } from "../../ui/errors";
import { FormAlert } from "../../ui/feedback";
import { useNotify } from "../../ui/notify";
import { useDeleteArtifact } from "./api";

/**
 * The Owner's Delete of one file (KIN-159 over the KIN-131 API): a danger outline button that confirms with the file's
 * name first; a refused delete keeps the dialog open with the reason. Callers render it only when the list's canDelete.
 */
export function DeleteArtifactButton({ taskId, a, size = "sm", anchor, onDeleted }: {
  taskId: string;
  a: Artifact;
  size?: "sm" | "md";
  /** An element where the file is listed (the preview's opener); defaults to this button. */
  anchor?: HTMLElement | null;
  onDeleted?: () => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const del = useDeleteArtifact(taskId);
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string>();
  const button = useRef<HTMLButtonElement>(null);
  const cancel = useCallback(() => {
    setConfirming(false);
    setError(undefined);
  }, []);
  return (
    <>
      <Button ref={button} variant="danger" size={size} aria-label={t("artifacts.deleteName", { name: a.name })}
        onClick={() => setConfirming(true)}>
        {t("artifacts.delete")}
      </Button>
      {confirming && (
        <ConfirmDialog
          title={t("artifacts.deleteTitle", { name: a.name })}
          text={t("artifacts.deleteText")}
          confirmLabel={t("artifacts.deleteConfirm")}
          cancelLabel={t("artifacts.deleteKeep")}
          busy={del.isPending}
          onCancel={cancel}
          onConfirm={() => {
            setError(undefined);
            del.mutate(a.id, {
              onSuccess: () => {
                setConfirming(false);
                notify(t("artifacts.deleted", { name: a.name }));
                const target = landing(anchor ?? button.current);
                onDeleted?.();
                // The card (and the buttons that held focus) is gone: land on the list's heading instead of <body>.
                setTimeout(() => focusHeading(target), 0);
              },
              onError: (e) => setError(errorMessage(t, e)),
            });
          }}
        >
          <FormAlert message={error} />
        </ConfirmDialog>
      )}
    </>
  );
}

/** Where focus goes once the file is gone: the Files panel, or the chat message that listed it. */
function landing(from: HTMLElement | null): HTMLElement | null {
  return from?.closest<HTMLElement>(".artifacts-panel, li[data-kind='message']") ?? null;
}

function focusHeading(container: HTMLElement | null) {
  if (!container?.isConnected) return;
  const target = container.querySelector<HTMLElement>("h2, h3, h4") ?? container;
  if (!target.hasAttribute("tabindex")) target.setAttribute("tabindex", "-1");
  target.focus();
}
