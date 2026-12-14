import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { BoardColumn, IssueCard } from "../../../api/types";
import { Button } from "../../../ui/Button";
import { useRequestLimits } from "../../request/api";
import { RequestDialog } from "../../request/RequestDialog";
import { columnTitle } from "./BoardCard";

/** "Add card" at the foot of a column: the form of a new task (KIN-369), for this column. */
export function AddCard({ projectId, column, onCreated }: {
  projectId: string;
  column: BoardColumn;
  /** Right before the board is read again with the new card. */
  onCreated: (card: IssueCard) => void;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const title = columnTitle(t, column);
  useRequestLimits(); // so that the form opens at once
  return (
    <>
      <Button variant="ghost" className="board-add" aria-haspopup="dialog" onClick={() => setOpen(true)}>
        <span aria-hidden="true">+</span> {t("board.addCard")}{" "}
        <span className="visually-hidden">{t("board.toColumn", { column: title })}</span>
      </Button>
      {open && (
        <RequestDialog target={{ kind: "card", projectId, column: { id: column.id, title }, onCreated }} onClose={() => setOpen(false)} />
      )}
    </>
  );
}
