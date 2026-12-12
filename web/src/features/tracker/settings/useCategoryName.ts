import { useCallback } from "react";
import { useTranslation } from "react-i18next";
import type { CategoryName } from "./model";

/** A column category's name in the user's language. */
export function useCategoryName(): CategoryName {
  const { t } = useTranslation();
  return useCallback((c) => t(`trackerSettings.category_${c}`), [t]);
}
