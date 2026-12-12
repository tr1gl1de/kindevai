import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { BlockerKind, BlockerList, BlockerWhoKind, Project } from "../../api/types";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { EmptyState, ErrorState, PageHeading } from "../../ui/feedback";
import { SelectField } from "../../ui/Field";
import { Skeleton } from "../../ui/Skeleton";
import { useUrlParams } from "../../ui/useUrlParams";
import { useProjects } from "../projects/api";
import { useBlockers } from "./api";
import { BlockerItem } from "./BlockerItem";
import { BLOCKER_KINDS, BLOCKER_WHO, grouped, isFiltered, NO_FILTERS, readFilters, writeFilters, type BlockerFilters } from "./model";
import "./blockers.css";

/** Changes the given filters and leaves the others as they are in the URL then (KIN-300). */
type ChangeFilters = (patch: Partial<BlockerFilters>) => void;

/**
 * Who and where blocks which task (KIN-247, KB KIN-A-33 F4): one entry per blocker with what holds the task, who acts,
 * what to do and a link to the place, the caller's own first. The filters and the order live in the URL.
 */
export function BlockersPage() {
  const { t } = useTranslation();
  const [params, changeParams] = useUrlParams();
  const filters = readFilters(params);
  const set: ChangeFilters = (patch) => changeParams((p) => writeFilters({ ...readFilters(p), ...patch }, p));
  const list = useBlockers(filters);
  const projects = useProjects();

  return (
    <div className="blockers-page">
      <PageHeading>{t("blockers.title")}</PageHeading>
      <p className="muted">{t("blockers.intro")}</p>
      <BlockerFilterBar filters={filters} onChange={set} summary={list.data?.summary} projects={projects.data ?? []} />
      {list.isPending ? (
        <Skeleton variant="card" lines={4} />
      ) : list.data && !(list.isError && isApiError(list.error, "not_found")) ? (
        <>
          {list.isError && (
            <div className="warning">
              <p role="alert">{t("blockers.stale", { error: errorMessage(t, list.error) })}</p>
              <Button size="sm" onClick={() => void list.refetch()}>{t("app.retry")}</Button>
            </div>
          )}
          <div aria-busy={list.isPlaceholderData}>
            <Groups list={list.data} filters={filters} onChange={set} />
          </div>
        </>
      ) : isApiError(list.error, "not_found") ? (
        <NoMatch onClear={() => set(NO_FILTERS)} />
      ) : (
        <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />
      )}
    </div>
  );
}

function Groups({ list, filters, onChange }: { list: BlockerList; filters: BlockerFilters; onChange: ChangeFilters }) {
  const { t } = useTranslation();
  if (list.blockers.length === 0) {
    // Only "For me" is on: an empty list is good news, not a filter that missed.
    if (filters.mine && !filters.projectId && !filters.kind && !filters.who) {
      return (
        <EmptyState
          mood="success"
          title={t("blockers.emptyMineTitle")}
          action={<Button onClick={() => onChange({ mine: false })}>{t("blockers.showAll")}</Button>}
        >
          <p>{t("blockers.emptyMineText")}</p>
        </EmptyState>
      );
    }
    if (isFiltered(filters)) return <NoMatch onClear={() => onChange(NO_FILTERS)} />;
    return (
      <EmptyState mood="success" title={t("blockers.emptyTitle")}>
        <p>{t("blockers.emptyText")}</p>
      </EmptyState>
    );
  }
  return (
    <>
      {grouped(list.blockers).map(({ group, items }) => (
        <Group key={group} title={t(`blockers.group_${group}`)} count={items.length}>
          {items.map((b) => (
            <BlockerItem key={b.id} b={b} />
          ))}
        </Group>
      ))}
      {list.truncated && <p className="muted">{t("blockers.truncated", { count: list.blockers.length })}</p>}
    </>
  );
}

function Group({ title, count, children }: { title: string; count: number; children: ReactNode }) {
  const id = useId();
  return (
    <section className="blocker-group" aria-labelledby={id}>
      <h2 id={id}>
        {title} <span className="muted blocker-group-count">{count}</span>
      </h2>
      <ul className="card-list">{children}</ul>
    </section>
  );
}

function NoMatch({ onClear }: { onClear: () => void }) {
  const { t } = useTranslation();
  return (
    <EmptyState title={t("blockers.noMatchTitle")} action={<Button onClick={onClear}>{t("blockers.clearFilters")}</Button>}>
      <p>{t("blockers.noMatchText")}</p>
    </EmptyState>
  );
}

/** The counts are of the chosen project, before the other filters (the API's summary). */
function BlockerFilterBar({ filters, onChange, summary, projects }: {
  filters: BlockerFilters;
  onChange: ChangeFilters;
  summary?: BlockerList["summary"];
  projects: Project[];
}) {
  const { t } = useTranslation();
  const counted = (label: string, n: number | undefined) => (n ? t("blockers.optionCount", { label, count: n }) : label);
  // Only what is there to choose, and the current choice: 23 kinds would bury the few that occur.
  const kinds = BLOCKER_KINDS.filter((k) => k === filters.kind || summary?.byKind[k]);
  const who = BLOCKER_WHO.filter((w) => w === filters.who || summary?.byWho[w]);
  return (
    <form aria-label={t("blockers.filtersLabel")} className="blocker-filters" onSubmit={(e) => e.preventDefault()}>
      <fieldset className="segmented blocker-scope">
        <legend>{t("blockers.scope")}</legend>
        {[false, true].map((mine) => (
          <label key={String(mine)}>
            <input type="radio" name="blocker-scope" checked={filters.mine === mine} onChange={() => onChange({ mine })} />
            {t(mine ? "blockers.scopeMine" : "blockers.scopeAll", { count: (mine ? summary?.mine : summary?.total) ?? 0 })}
          </label>
        ))}
      </fieldset>
      <SelectField label={t("blockers.filterProject")} measure="short" value={filters.projectId}
        onChange={(e) => onChange({ projectId: e.target.value })}>
        <option value="">{t("blockers.allProjects")}</option>
        {projects.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </SelectField>
      <SelectField label={t("blockers.filterKind")} measure="short" value={filters.kind}
        onChange={(e) => onChange({ kind: e.target.value as BlockerKind | "" })}>
        <option value="">{t("blockers.allKinds")}</option>
        {kinds.map((k) => (
          <option key={k} value={k}>
            {counted(t(`blockers.kind_${k}`), summary?.byKind[k])}
          </option>
        ))}
      </SelectField>
      <SelectField label={t("blockers.filterWho")} measure="short" value={filters.who}
        onChange={(e) => onChange({ who: e.target.value as BlockerWhoKind | "" })}>
        <option value="">{t("blockers.anyWho")}</option>
        {who.map((w) => (
          <option key={w} value={w}>
            {counted(t(`blockers.who_${w}`), summary?.byWho[w])}
          </option>
        ))}
      </SelectField>
      <SelectField label={t("blockers.sort")} measure="short" value={filters.sort}
        onChange={(e) => onChange({ sort: e.target.value === "impact" ? "impact" : "age" })}>
        <option value="age">{t("blockers.sort_age")}</option>
        <option value="impact">{t("blockers.sort_impact")}</option>
      </SelectField>
      {isFiltered(filters) && (
        <Button variant="ghost" onClick={() => onChange({ ...NO_FILTERS, sort: filters.sort })}>
          {t("blockers.clearFilters")}
        </Button>
      )}
    </form>
  );
}
