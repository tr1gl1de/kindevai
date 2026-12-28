import { useCallback, useEffect, useLayoutEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import type { OrchestratorFile, OrchestratorReport, ProjectChatMessage } from "../../api/types";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { ErrorState } from "../../ui/feedback";
import { formatBytes } from "../../ui/format";
import { Icon, type IconNode } from "../../ui/Icon";
import { errorIcon, infoIcon, queuesIcon, stopIcon, successIcon } from "../../ui/icons";
import { Spinner } from "../../ui/Spinner";
import { useProjectFiles } from "../artifacts/api";
import { ArtifactPreview } from "../artifacts/ArtifactPreview";
import { usePreview } from "../artifacts/ArtifactsPanel";
import { FileCard } from "../artifacts/FileCard";
import { underway, useStopReport, type ChatScope } from "./api";
import { clip, own } from "./text";

const STATE_KEY = {
  queued: "projectChat.report.queued",
  running: "projectChat.report.running",
  done: "projectChat.report.done",
  failed: "projectChat.report.failed",
  stopped: "projectChat.report.stopped",
} as const;
const ICON: Partial<Record<OrchestratorReport["state"], IconNode>> = { queued: queuesIcon, done: successIcon, failed: errorIcon, stopped: stopIcon };
/** Why a report failed (KIN-701's closed set). */
const FAILED_KEY = {
  timeout: "projectChat.report.why_timeout",
  budget: "projectChat.report.why_budget",
  not_taken: "projectChat.report.why_not_taken",
  changed_files: "projectChat.report.why_changed_files",
  runner_lost: "projectChat.report.why_runner_lost",
  empty: "projectChat.report.why_empty",
  storage: "projectChat.report.why_storage",
  no_repository: "projectChat.report.why_no_repository",
  checkout_failed: "projectChat.report.why_checkout_failed",
  cli_failed: "projectChat.report.why_cli_failed",
} as const;
/** Why it still waits. */
const WAIT_KEY = {
  no_runner: "projectChat.run.wait_no_runner",
  runners_busy: "projectChat.run.wait_runners_busy",
  no_agent: "projectChat.run.wait_no_agent",
  no_reading_agent: "projectChat.report.wait_no_reading_agent",
} as const;

/** The head of a report's line; an older line about it (`latest` false) only says that it was asked for. */
export function useReportWords() {
  const { t } = useTranslation();
  return useCallback((report: OrchestratorReport, latest: boolean, title?: string) => {
    if (!latest) return title ? t("projectChat.report.askedFor", { title: clip(title, 200) }) : t("projectChat.report.asked");
    const state = own(STATE_KEY, report.state);
    return state ? t(STATE_KEY[state]) : t("projectChat.report.unknown");
  }, [t]);
}

/** A report that moves on while the chat is open is said once: its line changes in place and is no new message. */
export function useSaidReports(reports: ReadonlyMap<string, ProjectChatMessage>, say: (words: string) => void) {
  const words = useReportWords();
  const seen = useRef(new Map<string, string>());
  useEffect(() => {
    for (const [id, m] of reports) {
      const was = seen.current.get(id);
      seen.current.set(id, m.report!.state);
      if (was !== undefined && was !== m.report!.state) say(words(m.report!, true));
    }
  });
}

/**
 * KIN-705: what a message carries of a report (KIN-704): how it stands, why it failed or waits, the way to stop it, and
 * its files. The title is the model's or a person's text: shown as text.
 */
export function MessageReport({ message: m, latest, projectId }: { message: ProjectChatMessage; latest: boolean; projectId: ChatScope }) {
  const { t } = useTranslation();
  const words = useReportWords();
  const stop = useStopReport(projectId);
  const { report } = m;
  const title = m.params?.untrusted?.title;
  // The Stop button goes with the run (and is disabled while it works): the focus stays on the card it was in.
  const card = useRef<HTMLDivElement>(null);
  const keepFocus = useCallback(() => card.current?.focus(), []);
  const files = m.files?.length ? <ReportFiles files={m.files} projectId={report?.projectId ?? projectId ?? undefined} /> : null;
  if (!report) return files;
  const why = !latest ? undefined
    : report.state === "failed" ? t(FAILED_KEY[own(FAILED_KEY, report.error) ?? "cli_failed"])
      : report.state === "queued" && own(WAIT_KEY, report.error) ? t(WAIT_KEY[own(WAIT_KEY, report.error)!]) : undefined;
  const unknown = report.state === "failed" && !own(FAILED_KEY, report.error);
  return (
    // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a fieldset is for form fields; this is a card that takes the focus
    <div ref={card} tabIndex={-1} role="group" aria-label={words(report, latest, title)}
      className={`chat-notice chat-report${latest && report.state === "failed" ? " chat-report-failed" : ""}`}>
      {latest && report.state === "running" ? <span className="chat-notice-icon chat-report-busy"><Spinner size="sm" /></span> : <Icon of={(latest && ICON[report.state]) || infoIcon} size={20} className="chat-notice-icon" />}
      <div className="stack chat-notice-body">
        <p className="row chat-notice-head">{words(report, latest, title)}</p>
        {latest && title && <p className="chat-plain-text">{clip(title, 200)}</p>}
        {why && <p className="chat-plain-text small">{unknown ? t("projectChat.report.why_unknown") : why}</p>}
        {files}
        {latest && underway(report.state) && (
          <StopReport title={title} pending={stop.isPending} onGone={keepFocus}
            onStop={() => {
              keepFocus();
              stop.mutate(report.id);
            }} />
        )}
        {latest && underway(report.state) && stop.isError && <p className="chat-plain-text small" role="alert">{errorMessage(t, stop.error)}</p>}
      </div>
    </div>
  );
}

function StopReport({ title, pending, onStop, onGone }: { title: string | undefined; pending: boolean; onStop: () => void; onGone: () => void }) {
  const { t } = useTranslation();
  const box = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = box.current!;
    return () => {
      if (el.contains(document.activeElement)) onGone();
    };
  }, [onGone]); // stable: the cleanup runs only when the button leaves the page
  return (
    <div ref={box} className="actions">
      <Button variant="ghost" size="sm" icon={<Icon of={stopIcon} />} loading={pending}
        aria-label={title ? t("projectChat.report.stopName", { title: clip(title, 80) }) : undefined}
        onClick={onStop}>
        {t("chat.stop")}
      </Button>
    </div>
  );
}

/**
 * The files of a message. The message names them; the project's file list (KIN-699) is what can still be downloaded, so a
 * file that was removed since is said to be gone and offers nothing.
 */
function ReportFiles({ files, projectId }: { files: OrchestratorFile[]; projectId: string | undefined }) {
  const { t, i18n } = useTranslation();
  const q = useProjectFiles(projectId, files.map((f) => f.id));
  const p = usePreview();
  const named = (f: OrchestratorFile) => <p className="chat-plain-text small">{f.name} · {formatBytes(f.size, i18n.language)}</p>;
  if (!projectId) {
    return (
      <div className="stack">
        <ul className="plain-list stack">{files.map((f) => <li key={f.id}>{named(f)}</li>)}</ul>
        <p className="chat-plain-text muted small">{t("projectChat.report.openProject")}</p>
      </div>
    );
  }
  if (q.isError && !q.data) return <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  const stored = new Map(q.data?.files.map((a) => [a.id, a]));
  const source = { projectId };
  return (
    <>
      <ul className="plain-list stack" aria-label={t("artifacts.answerFiles")}>
        {files.map((f) => {
          const a = stored.get(f.id);
          return (
            <li key={f.id}>
              {a ? <FileCard source={source} a={a} headingLevel={4} onPreview={p.show} />
                : q.data ? <p className="chat-plain-text muted small">{t("projectChat.report.gone", { name: f.name })}</p> : named(f)}
            </li>
          );
        })}
      </ul>
      {p.open && <ArtifactPreview source={source} a={p.open.a} opener={p.open.opener} onClose={p.close} />}
    </>
  );
}
