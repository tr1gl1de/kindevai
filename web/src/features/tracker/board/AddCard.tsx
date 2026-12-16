import { useTranslation } from "react-i18next";
import type { BoardColumn } from "../../../api/types";
import { Button } from "../../../ui/Button";
import { useRequestLimits } from "../../request/api";
import { columnTitle } from "./BoardCard";

/**
 * "Add card" at the foot of a column: opens the form of a new task (KIN-369) for this column. The board holds the form
 * (KIN-458), so it stays open while the column is hidden (one column at a time on a narrow window).
 */
export function AddCard({ column, onAdd }: { column: BoardColumn; onAdd: (column: BoardColumn) => void }) {
  const { t } = useTranslation();
  const title = columnTitle(t, column);
  useRequestLimits(); // so that the form opens at once
  return (
    <Button variant="ghost" className="board-add" aria-haspopup="dialog" data-add-to={column.id} onClick={() => onAdd(column)}>
      <span aria-hidden="true">+</span> {t("board.addCard")}{" "}
      <span className="visually-hidden">{t("board.toColumn", { column: title })}</span>
    </Button>
  );
}
