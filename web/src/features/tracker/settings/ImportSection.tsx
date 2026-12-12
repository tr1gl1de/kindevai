import { useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../../api/client";
import type { TrackerImport, TrackerSettings } from "../../../api/types";
import { Badge, type Tone } from "../../../ui/Badge";
import { Button, buttonClass } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { errorMessage } from "../../../ui/errors";
import { ErrorState, FormAlert, Loading } from "../../../ui/feedback";
import { SelectField } from "../../../ui/Field";
import { Meter } from "../../../ui/Meter";
import { useNotify } from "../../../ui/notify";
import { isImportRunning, useImportAction, useRefreshBoard, useTrackerImport } from "./importApi";
import { storedName } from "./model";
import { useCategoryName } from "./useCategoryName";

const TONES: Record<TrackerImport["state"], Tone> = {
  previewing: "info", ready: "info", importing: "info", linking: "info", completed: "success", failed: "danger", cancelled: "neutral",
};

/**
 * KIN-252: copies the open issues of the linked YouTrack project to the built-in board, once each. A separate action:
 * switching the source moves nothing (owner decision KIN-A-34 §12-3). First a preview with the column of each state,
 * then the import; both run on the server, so the page may be closed.
 */
export function ImportSection({ projectId, settings }: { projectId: string; settings: TrackerSettings }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const status = useTrackerImport(projectId);
  const run = useImportAction(projectId);
  const refreshBoard = useRefreshBoard(projectId);
  const imp = status.data?.import ?? undefined;
  const state = imp?.state;

  // Announce the end of a phase this page was watching.
  const seen = useRef(state);
  useEffect(() => {
    const before = seen.current;
    seen.current = state;
    if (!isImportRunning(before) || before === state || !state || isImportRunning(state)) return;
    if (before !== "previewing") refreshBoard();
    notify(t(`trackerImport.done_${state as "ready" | "completed" | "failed" | "cancelled"}`));
  }, [state, notify, refreshBoard, t]);

  if (status.isError && !status.data) {
    return <ErrorState message={errorMessage(t, status.error)} onRetry={() => void status.refetch()} />;
  }
  // A project without YouTrack has nothing to import: no section, unless an earlier import has a result to show.
  if (!status.data || (!status.data.available && !imp)) return null;

  const { available, reason, sourceProject } = status.data;
  const source = imp?.sourceProject ?? sourceProject ?? "";
  const error = run.error
    ? isApiError(run.error, "import_running") || isApiError(run.error, "import_not_ready") || isApiError(run.error, "conflict") ||
      isApiError(run.error, "import_not_running")
      ? t("trackerImport.changed")
      : isApiError(run.error, "not_linked") || isApiError(run.error, "not_local_tracker") || isApiError(run.error, "source_not_connected")
        ? t(`trackerImport.reason_${run.error.code as "not_linked" | "not_local_tracker" | "source_not_connected"}`)
        : errorMessage(t, run.error)
    : undefined;
  const preview = (label: string) => (
    <Button onClick={() => run.mutate({ action: "preview" })} loading={run.isPending && run.variables.action === "preview"} disabled={run.isPending || !available}>
      {label}
    </Button>
  );
  const cancel = (
    <Button onClick={() => run.mutate({ action: "cancel" })} loading={run.isPending && run.variables.action === "cancel"} disabled={run.isPending}>
      {t("trackerImport.cancel")}
    </Button>
  );

  let body: ReactNode;
  if (!imp) {
    body = (
      <>
        <p>{t("trackerImport.intro", { source })}</p>
        <div className="tracker-import-actions">{preview(t("trackerImport.check"))}</div>
      </>
    );
  } else if (imp.state === "previewing") {
    body = (
      <>
        <Loading label={t("trackerImport.reading", { count: imp.counts.found })} />
        <div className="tracker-import-actions">{cancel}</div>
      </>
    );
  } else if (imp.state === "ready") {
    body = (
      <Preview
        key={imp.id}
        imp={imp}
        settings={settings}
        again={preview(t("trackerImport.again"))}
        busy={run.isPending && run.variables.action === "start"}
        disabled={run.isPending || !available}
        onStart={(stateColumns) => run.mutate({ action: "start", body: { importId: imp.id, stateColumns } })}
      />
    );
  } else if (isImportRunning(imp.state)) {
    const total = imp.counts.imported + imp.counts.pending;
    const text = t("trackerImport.progress", { done: imp.counts.imported, total });
    body = (
      <>
        <Meter
          label={t(imp.state === "linking" ? "trackerImport.linking" : "trackerImport.importing")}
          value={total ? (100 * imp.counts.imported) / total : 100}
          valueText={text}
          tone="ok"
        />
        <p className="muted">{t("trackerImport.leave")}</p>
        <div className="tracker-import-actions">{cancel}</div>
      </>
    );
  } else {
    body = (
      <>
        {imp.state === "failed" && <p>{t(`trackerImport.error_${imp.error ?? "internal"}`)}</p>}
        <Result imp={imp} />
        <div className="tracker-import-actions">
          {imp.canContinue && (
            <Button variant="primary" onClick={() => run.mutate({ action: "start", body: { importId: imp.id } })}
              loading={run.isPending && run.variables.action === "start"} disabled={run.isPending || !available}>
              {t("trackerImport.continue")}
            </Button>
          )}
          {preview(t("trackerImport.again"))}
          {imp.counts.imported > 0 && (
            <Link className={buttonClass("ghost")} to={`/projects/${encodeURIComponent(projectId)}/board`}>
              {t("trackerImport.openBoard")}
            </Link>
          )}
        </div>
      </>
    );
  }

  return (
    <Card
      title={t("trackerImport.title")}
      headingLevel={3}
      className="tracker-import"
      actions={imp && <Badge tone={TONES[imp.state]}>{t(`trackerImport.state_${imp.state}`)}</Badge>}
    >
      <FormAlert message={error} />
      {!available && reason && <p>{t(`trackerImport.reason_${reason}`)}</p>}
      {body}
    </Card>
  );
}

function Preview({ imp, settings, again, busy, disabled, onStart }: {
  imp: TrackerImport;
  settings: TrackerSettings;
  again: ReactNode;
  busy: boolean;
  disabled: boolean;
  onStart: (stateColumns: Record<string, string>) => void;
}) {
  const { t } = useTranslation();
  const categoryName = useCategoryName();
  const [columns, setColumns] = useState<Record<string, string>>(() => Object.fromEntries(imp.states.map((s) => [s.name, s.columnId])));
  const n = imp.counts.pending;
  return (
    <>
      <p>
        {n > 0
          ? t("trackerImport.found", { count: n, source: imp.sourceProject })
          : t("trackerImport.nothing", { source: imp.sourceProject })}
      </p>
      {imp.truncated && <p>{t("trackerImport.truncated")}</p>}
      {n > 0 && (
        <fieldset className="tracker-fieldset">
          <legend>{t("trackerImport.statesTitle")}</legend>
          <p className="muted">{t("trackerImport.statesHint")}</p>
          <div className="tracker-states">
            {imp.states.map((s) => (
              <SelectField
                key={s.name}
                label={t("trackerImport.stateLabel", { state: s.name || t("trackerImport.noState"), count: s.count })}
                value={columns[s.name]}
                onChange={(e) => setColumns({ ...columns, [s.name]: e.target.value })}
              >
                {settings.columns.map((c) => (
                  <option key={c.id} value={c.id}>
                    {storedName(c, categoryName)}
                  </option>
                ))}
              </SelectField>
            ))}
          </div>
        </fieldset>
      )}
      <div>
        <h4>{t("trackerImport.leftTitle")}</h4>
        <ul className="tracker-consequences">
          {imp.counts.existing > 0 && <li>{t("trackerImport.existing", { count: imp.counts.existing })}</li>}
          {imp.counts.deleted > 0 && <li>{t("trackerImport.deleted", { count: imp.counts.deleted })}</li>}
          {imp.counts.skipped > 0 && <li>{t("trackerImport.skipped", { count: imp.counts.skipped })}</li>}
          <li>
            {imp.counts.attachments > 0 ? t("trackerImport.attachments", { count: imp.counts.attachments }) : t("trackerImport.attachmentsNone")}
          </li>
          <li>{t("trackerImport.people")}</li>
          <li>{t("trackerImport.closed")}</li>
          <li>{t("trackerImport.youtrackKept")}</li>
        </ul>
      </div>
      <Skipped imp={imp} />
      <div className="tracker-import-actions">
        {n > 0 && (
          <Button variant="primary" onClick={() => onStart(columns)} loading={busy} disabled={disabled}>
            {t("trackerImport.start", { count: n })}
          </Button>
        )}
        {again}
      </div>
    </>
  );
}

/** What an import did, and what it left out. */
function Result({ imp }: { imp: TrackerImport }) {
  const { t } = useTranslation();
  const c = imp.counts;
  const lines: [number, string][] = [
    [c.pending, t("trackerImport.pending", { count: c.pending })],
    [c.existing, t("trackerImport.existing", { count: c.existing })],
    [c.deleted, t("trackerImport.deleted", { count: c.deleted })],
    [c.skipped, t("trackerImport.skipped", { count: c.skipped })],
    [c.attachments, t("trackerImport.attachments", { count: c.attachments })],
    [c.commentsSkipped, t("trackerImport.commentsSkipped", { count: c.commentsSkipped })],
    [c.labelsSkipped, t("trackerImport.labelsSkipped", { count: c.labelsSkipped })],
    [c.linksSkipped, t("trackerImport.linksSkipped", { count: c.linksSkipped })],
    [c.textsCut, t("trackerImport.textsCut", { count: c.textsCut })],
  ];
  const left = lines.filter(([n]) => n > 0);
  return (
    <>
      <p>{t("trackerImport.result", { issues: c.imported, comments: c.comments, links: c.links })}</p>
      {left.length > 0 && (
        <ul className="tracker-consequences">
          {left.map(([, text]) => (
            <li key={text}>{text}</li>
          ))}
        </ul>
      )}
      <Skipped imp={imp} />
    </>
  );
}

function Skipped({ imp }: { imp: TrackerImport }) {
  const { t } = useTranslation();
  if (imp.skipped.length === 0) return null;
  const more = imp.counts.skipped - imp.skipped.length;
  return (
    <details>
      <summary>{t("trackerImport.skippedList")}</summary>
      <ul className="tracker-consequences">
        {imp.skipped.map((s) => (
          <li key={s.key}>
            {s.key}: {t(`trackerImport.skip_${s.reason}`)}
          </li>
        ))}
        {more > 0 && <li>{t("trackerImport.skippedMore", { count: more })}</li>}
      </ul>
    </details>
  );
}
