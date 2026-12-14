import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { IssueLabel, Member } from "../../../api/types";
import { Button } from "../../../ui/Button";
import { SelectField, TextField } from "../../../ui/Field";
import { activeFilterCount, NO_FILTERS, PRIORITIES, type BoardFilters } from "./model";

/** Typing in the search box updates the URL (and the query) after a short pause, not on every key. */
const SEARCH_DEBOUNCE_MS = 300;

/**
 * The board's filters (assignee, label, priority, blocked, text), kept in the page URL so a filtered board can be
 * shared and survives a reload. Labels come with the board.
 */
export function BoardFilterBar({
  filters,
  onChange,
  onSearch,
  members,
  labels,
}: {
  filters: BoardFilters;
  onChange: (f: BoardFilters) => void;
  /** Sets only the text filter (the other filters as they are in the URL then). */
  onSearch: (q: string) => void;
  members: Member[];
  labels: IssueLabel[];
}) {
  const { t } = useTranslation();
  const [q, setQ] = useState(filters.q);
  const [urlQ, setUrlQ] = useState(filters.q);
  const timer = useRef<number | undefined>(undefined);
  // The URL changed elsewhere (back button, Clear filters): the box follows it.
  if (filters.q !== urlQ) {
    setUrlQ(filters.q);
    setQ(filters.q);
  }
  useEffect(() => () => window.clearTimeout(timer.current), []);

  const search = (text: string) => {
    setQ(text);
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => onSearch(text), SEARCH_DEBOUNCE_MS);
  };
  const set = (patch: Partial<BoardFilters>) => onChange({ ...filters, ...patch });
  const active = activeFilterCount(filters);

  return (
    <form
      aria-label={t("board.filtersLabel")}
      className="board-filters"
      onSubmit={(e) => {
        e.preventDefault();
        window.clearTimeout(timer.current);
        onSearch(q);
      }}
    >
      <TextField
        label={t("board.search")}
        type="search"
        value={q}
        placeholder={t("board.searchHint")}
        autoComplete="off"
        measure="short"
        onChange={(e) => search(e.target.value)}
      />
      <SelectField label={t("board.assignee")} measure="short" value={filters.assignee} onChange={(e) => set({ assignee: e.target.value })}>
        <option value="">{t("board.anyone")}</option>
        <option value="agent">{t("board.agent")}</option>
        <option value="none">{t("board.unassigned")}</option>
        {members.map((m) => (
          <option key={m.userId} value={`user:${m.userId}`}>
            {m.login}
          </option>
        ))}
      </SelectField>
      <SelectField label={t("board.label")} measure="short" value={filters.label} onChange={(e) => set({ label: e.target.value })}>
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
        onChange={(e) => set({ priority: e.target.value as BoardFilters["priority"] })}
      >
        <option value="">{t("board.anyPriority")}</option>
        {PRIORITIES.map((p) => (
          <option key={p} value={p}>
            {t(`board.priority_${p}`)}
          </option>
        ))}
      </SelectField>
      <label className="board-filter-check">
        <input type="checkbox" checked={filters.blocked} onChange={(e) => set({ blocked: e.target.checked })} />
        {t("board.blockedOnly")}
      </label>
      {active > 0 && (
        <Button
          variant="ghost"
          className="board-filter-clear"
          onClick={() => {
            window.clearTimeout(timer.current);
            onChange(NO_FILTERS);
          }}
        >
          {t("board.clearFilters")}
        </Button>
      )}
    </form>
  );
}
