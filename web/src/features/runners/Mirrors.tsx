import { useId, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { MirrorPrune, MirrorUsage, Runner } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { closeWhenRefused, isRefused } from "../../ui/refusal";
import { formatBytes, formatDateTime } from "../../ui/format";
import { usePruneMirrors, useRunnerMirrors } from "./api";
import { Name } from "../../ui/CliText";

/** Per-repository mirror sizes (KIN-168): names only, largest first; "at least" for a walk cut short. */
export function MirrorTable({ mirrors, caption }: { mirrors: MirrorUsage[]; caption: ReactNode }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const size = (m: MirrorUsage) =>
    m.partial ? t("storagePage.atLeast", { size: formatBytes(m.bytes, lng) }) : formatBytes(m.bytes, lng);
  return (
    <div className="table-wrap">
      <table className="compact">
        <caption>{caption}</caption>
        <thead>
          <tr>
            <th scope="col">{t("mirrors.colRepository")}</th>
            <th scope="col">{t("storagePage.colSize")}</th>
          </tr>
        </thead>
        <tbody>
          {mirrors.map((m) => (
            <tr key={m.repository}>
              <th scope="row">
                <code>{m.repository}</code>
              </th>
              <td>{size(m)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** The prune's outcome in one line (pending, done, failed, timed out). */
function PruneStatus({ p }: { p: MirrorPrune }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const when = formatDateTime(p.completedAt ?? p.requestedAt, lng);
  switch (p.status) {
    case "pending":
      return (
        <p className="muted">
          <output>{t("mirrors.prunePending")}</output>
        </p>
      );
    case "timed_out":
      return (
        <p className="warning">
          <output>{t("mirrors.pruneTimedOut")}</output>
        </p>
      );
    case "failed":
      return (
        <p className="warning">
          <output>{t(p.code === "busy" ? "mirrors.pruneBusy" : "mirrors.pruneFailed", { date: when })}</output>
        </p>
      );
    default:
      return (
        <div>
          <p>
            <output>
              {t("mirrors.pruneDone", { size: formatBytes(p.freedBytes, lng), count: p.removed.length, date: when })}
              {p.removed.length > 0 && (
                <>
                  {": "}
                  {p.removed.map((m, i) => (
                    <span key={m.repository}>
                      {i > 0 && ", "}
                      <code><Name>{m.repository}</Name></code>
                    </span>
                  ))}
                </>
              )}
            </output>
          </p>
          {p.skipped > 0 && <p className="muted small">{t("mirrors.pruneSkipped", { count: p.skipped })}</p>}
        </div>
      );
  }
}

/**
 * Repository mirrors of a runner (KIN-168, Owner): what each mirror takes on disk, from the runner's own measurement
 * (ai-runner run --measure-space), and "Prune unused mirrors" — the runner deletes the mirrors of repositories none
 * of its projects or running tasks uses, after a confirmation and a step-up (it deletes data).
 */
export function MirrorsSection({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const q = useRunnerMirrors(runner.id);
  const prune = usePruneMirrors(runner.id);
  const hintId = useId();
  const [confirm, setConfirm] = useState(false);
  const [error, setError] = useState<string>();
  const online = runner.status === "approved" && runner.availability === "online";
  const data = useShownData(q);
  closeWhenRefused(q, confirm, () => setConfirm(false));
  const pending = data?.prune?.status === "pending";

  async function run() {
    setError(undefined);
    try {
      await prune.mutateAsync();
    } catch (err) {
      setError(errorMessage(t, err)); // a step-up is asked for by the shell (KIN-442)
    } finally {
      setConfirm(false);
    }
  }

  const total = data?.mirrors.reduce((n, m) => n + m.bytes, 0) ?? 0;
  return (
    <Card flat title={t("mirrors.title")} className="page-section">
      <p className="muted">{t("mirrors.hint")}</p>
      <FormAlert message={error} />
      {!data ? (
        q.isError && <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : !data.measuredAt ? (
        <p className="muted">
          {t("mirrors.notMeasured")} <code className="cli-flag">ai-runner run --measure-space</code>
        </p>
      ) : data.mirrors.length === 0 ? (
        <p className="muted">{t("mirrors.none", { date: formatDateTime(data.measuredAt, lng) })}</p>
      ) : (
        <>
          <MirrorTable
            mirrors={data.mirrors}
            caption={
              <>
                <span className="visually-hidden">{t("mirrors.title")}</span>
                <span className="muted small">
                  {t("mirrors.measured", { date: formatDateTime(data.measuredAt, lng), size: formatBytes(total, lng) })}
                </span>
              </>
            }
          />
          {data.mirrors.some((m) => m.partial) && <p className="muted small">{t("storagePage.partialNote")}</p>}
        </>
      )}
      {data?.prune && <PruneStatus p={data.prune} />}
      <div className="form-actions">
        <Button
          variant="danger"
          disabled={!online || pending || isRefused(q)}
          loading={prune.isPending}
          loadingText={t("form.submitting")}
          aria-describedby={hintId}
          onClick={() => setConfirm(true)}
        >
          {t("mirrors.prune")}
        </Button>
        <span id={hintId} className="field-hint">
          {online ? t("mirrors.pruneHint") : t("mirrors.pruneOffline")}
        </span>
      </div>
      {confirm && (
        <ConfirmDialog
          title={t("mirrors.confirmTitle", { name: runner.hostname })}
          text={t("mirrors.confirmText")}
          confirmLabel={t("mirrors.confirm")}
          cancelLabel={t("users.cancel")}
          busy={prune.isPending}
          onConfirm={() => void run()}
          onCancel={() => setConfirm(false)}
        />
      )}
    </Card>
  );
}
