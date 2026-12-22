import { useTranslation } from "react-i18next";
import type { InstructionChange, RepositoryRead, WorkspaceChanges, WorkspacePrepared } from "../../api/types";
import { Badge, LevelBadge } from "../../ui/Badge";
import { ErrorState } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { formatBytes } from "../../ui/format";
import { useAttemptWorkspace } from "./attemptApi";
import { Skeleton } from "../../ui/Skeleton";

interface Props {
  taskId: string;
  stepId: string;
  fence: number;
  number: number;
  live: boolean;
}

const short = (sha: string) => sha.slice(0, 12);
const statuses = ["A", "M", "D", "T"] as const;

/**
 * An attempt's worktree as the runner reported it (KIN-29/70): branch, base and head commits, the repository's
 * instruction files and the changed files. Paths and hashes are the runner's (untrusted) data: rendered as text only.
 */
export function AttemptWorkspace({ taskId, stepId, fence, number, live }: Props) {
  const { t } = useTranslation();
  const q = useAttemptWorkspace(taskId, stepId, fence, live);
  const data = useShownData(q);
  if (q.isPending)
    return <Skeleton label={t("tasks.wsLoading")} lines={2} />;
  if (!data) return <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  const { prepared, changes } = data;
  if (!prepared && !changes) return <p className="muted">{t("tasks.wsNone")}</p>;
  const branch = changes?.branch || prepared?.branch;
  const baseSha = prepared?.baseSha || changes?.baseSha;
  return (
    <section className="attempt-workspace" aria-label={t("tasks.wsShow", { n: number })}>
      <dl className="details">
        {prepared?.repository && (
          <>
            <dt>{t("tasks.repository")}</dt>
            <dd>
              <code>{prepared.repository}</code>
            </dd>
          </>
        )}
        {branch && (
          <>
            <dt>{t("tasks.wsBranch")}</dt>
            <dd>
              <code>{branch}</code>
            </dd>
          </>
        )}
        {prepared?.base && (
          <>
            <dt>{t("tasks.wsBaseBranch")}</dt>
            <dd>
              <code>{prepared.base}</code>
            </dd>
          </>
        )}
        {baseSha && (
          <>
            <dt>{t("tasks.wsBaseCommit")}</dt>
            <dd>
              <code>{short(baseSha)}</code>
            </dd>
          </>
        )}
        <dt>{t("tasks.wsHeadCommit")}</dt>
        <dd>
          {changes?.headSha ? (
            <code>{short(changes.headSha)}</code>
          ) : (
            <span className="muted">{live ? t("tasks.wsHeadPending") : t("tasks.wsHeadNone")}</span>
          )}
        </dd>
      </dl>
      {prepared && <Instructions prepared={prepared} changed={changes?.instructionsChanged ?? []} number={number} />}
      {!!prepared?.reads?.length && <Reads reads={prepared.reads} number={number} />}
      <Changes changes={changes} number={number} live={live} />
    </section>
  );
}

const MISSING = ["not_in_project", "off", "no_access", "fetch_failed", "too_large", "no_space", "timeout", "failed"] as const;

/** The project's other repositories the agent could read (KIN-329), and those it did not get. */
function Reads({ reads, number }: { reads: RepositoryRead[]; number: number }) {
  const { t } = useTranslation();
  const what = (r: RepositoryRead) =>
    r.missing
      ? t(`tasks.wsReadMissing_${MISSING.find((m) => m === r.missing) ?? "failed"}`)
      : [t("tasks.wsRead", { branch: r.branch ?? "", sha: short(r.sha ?? "") }), ...(r.leftOut ? [t("tasks.wsReadLeftOut", { n: r.leftOut })] : [])].join(" · ");
  return (
    <>
      <h5>{t("tasks.wsReadsTitle")}</h5>
      <p className="muted">{t("tasks.wsReadsHint")}</p>
      <ul className="plain-list ws-files" aria-label={t("tasks.wsReadsCaption", { n: number })}>
        {reads.map((r) => (
          <li key={r.repository}>
            <code className="ws-path">{r.repository}</code> {what(r)}
          </li>
        ))}
      </ul>
    </>
  );
}

interface Row {
  path: string;
  sha256: string;
  size?: number;
  symlink?: boolean;
  note?: "wsInstrChanged" | "wsInstrAdded" | "wsInstrRemoved";
}

/** The manifest at the start of the attempt, with what changed during it marked in words (never colour alone). */
function instructionRows(prepared: WorkspacePrepared, changed: InstructionChange[]): Row[] {
  const byPath = new Map(changed.map((c) => [c.path, c]));
  const rows: Row[] = prepared.instructions.map((f) => {
    const c = byPath.get(f.path);
    return { ...f, note: c ? (c.after ? "wsInstrChanged" : "wsInstrRemoved") : undefined };
  });
  const known = new Set(prepared.instructions.map((f) => f.path));
  for (const c of changed) {
    if (!known.has(c.path) && c.after) rows.push({ path: c.path, sha256: c.after, note: "wsInstrAdded" });
  }
  return rows;
}

function Instructions({ prepared, changed, number }: { prepared: WorkspacePrepared; changed: InstructionChange[]; number: number }) {
  const { t, i18n } = useTranslation();
  const rows = instructionRows(prepared, changed);
  return (
    <>
      <h5>{t("tasks.wsInstructionsTitle")}</h5>
      <p className="muted">{t("tasks.wsInstructionsHint")}</p>
      {rows.length === 0 ? (
        <p className="muted">{t("tasks.wsInstructionsEmpty")}</p>
      ) : (
        <div className="table-wrap">
          <table>
            <caption className="visually-hidden">{t("tasks.wsInstructionsCaption", { n: number })}</caption>
            <thead>
              <tr>
                <th scope="col">{t("tasks.wsColPath")}</th>
                <th scope="col">{t("tasks.wsColSha")}</th>
                <th scope="col">{t("tasks.wsColSize")}</th>
                <th scope="col">{t("tasks.wsColNotes")}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r, i) => (
                <tr key={`${i}:${r.path}`} className={r.note ? "ws-changed" : undefined}>
                  <td className="ws-path">
                    <code>{r.path}</code>
                  </td>
                  <td>
                    <code>{short(r.sha256)}</code>
                  </td>
                  <td>{r.size === undefined ? "—" : formatBytes(r.size, i18n.language)}</td>
                  <td>
                    {r.symlink && <Badge>{t("tasks.wsSymlink")}</Badge>}
                    {r.note && <LevelBadge level="warning">{t(`tasks.${r.note}`)}</LevelBadge>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {prepared.instructionsTruncated && <p className="muted">{t("tasks.wsInstructionsTruncated")}</p>}
    </>
  );
}

function Changes({ changes, number, live }: { changes: WorkspaceChanges | null; number: number; live: boolean }) {
  const { t } = useTranslation();
  if (!changes) {
    return (
      <>
        <h5>{t("tasks.wsChangesTitle")}</h5>
        <p className="muted">{live ? t("tasks.wsChangesPending") : t("tasks.wsChangesNone")}</p>
      </>
    );
  }
  const counts = statuses
    .map((s) => [s, changes.files.filter((f) => f.status === s).length] as const)
    .filter(([, n]) => n > 0)
    .map(([s, n]) => t(`tasks.wsCount_${s}`, { n }))
    .join(" · ");
  const known = (s: string): s is (typeof statuses)[number] => (statuses as readonly string[]).includes(s);
  return (
    <>
      <h5>{t("tasks.wsChangesTitle")}</h5>
      {changes.files.length === 0 ? (
        <p className="muted">{t("tasks.wsChangesEmpty")}</p>
      ) : (
        <>
          <p>{counts}</p>
          <ul className="plain-list ws-files" aria-label={t("tasks.wsChangesCaption", { n: number })}>
            {changes.files.map((f, i) => (
              <li key={`${i}:${f.path}`}>
                <Badge tone={f.status === "D" ? "danger" : "neutral"}>{known(f.status) ? t(`tasks.wsStatus_${f.status}`) : f.status}</Badge>{" "}
                <code className="ws-path">{f.path}</code>
              </li>
            ))}
          </ul>
        </>
      )}
      {(changes.truncated || changes.filesTotal > changes.files.length) && (
        <p className="muted">{t("tasks.wsChangesTruncated", { shown: changes.files.length, total: changes.filesTotal })}</p>
      )}
      {changes.files.length > 0 && <p className="muted">{t("tasks.wsRenames")}</p>}
    </>
  );
}
