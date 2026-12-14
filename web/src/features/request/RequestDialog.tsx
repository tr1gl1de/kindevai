import { useId } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { Dialog } from "../../ui/Dialog";
import { useNotify } from "../../ui/notify";
import type { Created, Target } from "./api";
import { RequestActions, RequestFields } from "./RequestFields";
import { useRequestForm } from "./useRequestForm";

/**
 * The form as a dialog, the same for "New task" and for a card of the board. Closing needs no question: what was written is
 * kept on this device and comes back with the form.
 */
export function RequestDialog({ target, onClose }: { target: Target; onClose: (created: boolean) => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const navigate = useNavigate();
  const id = useId();
  const done = (c: Created) => {
    onClose(true);
    if (target.kind === "card") {
      notify(t("board.created", { key: c.key ?? "", column: target.column.title }), { action: { label: t("board.openCreated"), run: () => void navigate(c.href) } });
    } else {
      notify(t("tasks.created", { title: c.title }));
      void navigate(c.href); // KIN-184: the next step (Plan with AI) is on the task page
    }
  };
  const form = useRequestForm(target, done);
  const open = () => {
    if (!form.created) return;
    onClose(true);
    void navigate(form.created.href);
  };
  const close = () => {
    if (form.phase === "left") return open(); // it exists: the missing files can be added on its page
    if (form.phase !== "write") return; // a moment: it is being created
    if (form.dirty) notify(t("request.keptDraft"));
    onClose(false);
  };
  return (
    <Dialog title={t(target.kind === "card" ? "request.cardIn" : "tasks.createTitle", { column: target.kind === "card" ? target.column.title : "" })} onClose={close} stays={form.phase !== "write"}
      footer={<RequestActions form={form} id={id} onCancel={close} onOpen={open} />}>
      <RequestFields form={form} id={id} />
    </Dialog>
  );
}
