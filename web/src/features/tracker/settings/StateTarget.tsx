import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import type { ColumnCategory } from "../../../api/types";
import { firstOf } from "./model";

export interface NamedColumn {
  category: ColumnCategory;
  name: string;
}

/** Where a card goes for a category: the category, and its first column when that has a name of its own. */
export function stateTarget(t: TFunction, category: ColumnCategory | "", columns: NamedColumn[]): string {
  if (!category) return t("trackerSettings.stateLeave");
  const label = t(`trackerSettings.category_${category}`);
  const column = firstOf(columns, category);
  if (!column) return t("trackerSettings.stateNoColumn", { category: label });
  return column.name === label ? label : t("trackerSettings.stateTo", { category: label, column: column.name });
}

export function StateTarget({ category, columns }: { category: ColumnCategory | ""; columns: NamedColumn[] }) {
  const { t } = useTranslation();
  return <>{stateTarget(t, category, columns)}</>;
}
