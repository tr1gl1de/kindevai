import { useTranslation } from "react-i18next";
import type { IssueLabel, Member } from "../../../api/types";
import { SelectField } from "../../../ui/Field";
import { FilterBar, FilterCheck, FilterText } from "../../../ui/FilterBar";
import { activeFilterCount, FILTERS_IN_A_LINE, NO_FILTERS, PRIORITIES, type BoardFilters } from "./model";

/**
 * The board's filters (assignee, label, priority, blocked, text), kept in the page URL so a filtered board can be
 * shared and survives a reload. Labels come with the board.
 */
export function BoardFilterBar({
  filters,
  onChange,
  members,
  labels,
}: {
  filters: BoardFilters;
  /** Sets the given filters; the others stay as they are in the URL then (KIN-300). */
  onChange: (patch: Partial<BoardFilters>) => void;
  members: Member[];
  labels: IssueLabel[];
}) {
  const { t } = useTranslation();
  return (
    <FilterBar
      collapseBelow={FILTERS_IN_A_LINE}
      label={t("board.filtersLabel")}
      active={activeFilterCount({ ...filters, q: "" })}
      onClear={() => onChange(NO_FILTERS)}
      lead={<FilterText label={t("board.search")} type="search" placeholder={t("board.searchHint")} value={filters.q} onChange={(q) => onChange({ q })} />}
    >
      <SelectField label={t("board.assignee")} measure="short" value={filters.assignee} onChange={(e) => onChange({ assignee: e.target.value })}>
        <option value="">{t("board.anyone")}</option>
        <option value="agent">{t("board.agent")}</option>
        <option value="none">{t("board.unassigned")}</option>
        {members.map((m) => (
          <option key={m.userId} value={`user:${m.userId}`}>
            {m.login}
          </option>
        ))}
      </SelectField>
      <SelectField label={t("board.label")} measure="short" value={filters.label} onChange={(e) => onChange({ label: e.target.value })}>
        <option value="">{t("board.anyLabel")}</option>
        {labels.map((l) => (
          <option key={l.id} value={l.id}>
            {l.name}
          </option>
        ))}
      </SelectField>
      <SelectField
        label={t("board.priority")}
        measure="short"
        value={filters.priority}
        onChange={(e) => onChange({ priority: e.target.value as BoardFilters["priority"] })}
      >
        <option value="">{t("board.anyPriority")}</option>
        {PRIORITIES.map((p) => (
          <option key={p} value={p}>
            {t(`board.priority_${p}`)}
          </option>
        ))}
      </SelectField>
      <FilterCheck label={t("board.blockedOnly")} checked={filters.blocked} onChange={(blocked) => onChange({ blocked })} />
    </FilterBar>
  );
}
