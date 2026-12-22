import { useTranslation } from "react-i18next";
import type { YouTrackFacets } from "../../../api/types";
import { SelectField } from "../../../ui/Field";
import { FilterBar, FilterCheck, FilterText } from "../../../ui/FilterBar";
import { FILTERS_IN_A_LINE } from "../board/model";
import { issueFilterCount, NO_ISSUE_FILTERS, type IssueFilters, type IssuesView } from "./model";

const NONE: YouTrackFacets = { assignees: [], priorities: [], tags: [], states: [] };

/** The board's and the list's filters; the values to choose from are the ones the issues have. */
export function IssueFilterBar({ filters, view, facets = NONE, onChange }: {
  filters: IssueFilters;
  view: IssuesView;
  facets?: YouTrackFacets;
  onChange: (patch: Partial<IssueFilters>) => void;
}) {
  const { t } = useTranslation();
  // A value from a shared address that no issue has any more stays in the list, or the control would show another one.
  const options = (values: string[], chosen: string) =>
    (chosen && !values.includes(chosen) ? [chosen, ...values] : values).map((v) => (
      <option key={v} value={v}>
        {v}
      </option>
    ));
  const people = facets.assignees.map((a) => a.login);
  return (
    <FilterBar
      collapseBelow={FILTERS_IN_A_LINE}
      label={t("board.filtersLabel")}
      active={issueFilterCount({ ...filters, q: "" })}
      onClear={() => onChange(NO_ISSUE_FILTERS)}
      lead={<FilterText label={t("board.search")} type="search" placeholder={t("youtrackIssues.searchHint")} value={filters.q} onChange={(q) => onChange({ q })} />}
    >
      <SelectField label={t("board.assignee")} measure="short" value={filters.assignee} onChange={(e) => onChange({ assignee: e.target.value })}>
        <option value="">{t("board.anyone")}</option>
        <option value="none">{t("board.unassigned")}</option>
        {filters.assignee && filters.assignee !== "none" && !people.includes(filters.assignee) && <option value={filters.assignee}>{filters.assignee}</option>}
        {facets.assignees.map((a) => (
          <option key={a.login} value={a.login}>
            {a.name || a.login}
          </option>
        ))}
      </SelectField>
      {(view === "list" || filters.state) && (
        <SelectField label={t("youtrackIssues.state")} measure="short" value={filters.state} onChange={(e) => onChange({ state: e.target.value })}>
          <option value="">{t("youtrackIssues.anyState")}</option>
          {options(facets.states, filters.state)}
        </SelectField>
      )}
      <SelectField label={t("board.priority")} measure="short" value={filters.priority} onChange={(e) => onChange({ priority: e.target.value })}>
        <option value="">{t("board.anyPriority")}</option>
        {options(facets.priorities, filters.priority)}
      </SelectField>
      <SelectField label={t("youtrackIssues.tag")} measure="short" value={filters.tag} onChange={(e) => onChange({ tag: e.target.value })}>
        <option value="">{t("youtrackIssues.anyTag")}</option>
        {options(facets.tags, filters.tag)}
      </SelectField>
      <FilterCheck label={t("youtrackIssues.withAgent")} checked={filters.agent} onChange={(agent) => onChange({ agent })} />
    </FilterBar>
  );
}
