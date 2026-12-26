import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Runner } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { errorMessage, useShownData } from "../../ui/errors";
import { closeWhenRefused } from "../../ui/refusal";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { formatBytes, formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { terminalRecordingURL, useEndTerminalSession, useTerminalRecordings, useTerminalSessions } from "./api";
import "./runners.css";

/** Open terminal sessions on this runner, which the Owner can end, and the stored recordings (KIN-139). */
export function TerminalSessionsSection({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const sessions = useTerminalSessions(runner.id);
  const recordings = useTerminalRecordings(runner.id);
  const end = useEndTerminalSession(runner.id);
  const [confirm, setConfirm] = useState<string | null>(null);
  const [error, setError] = useState<string>();
  const data = useShownData(sessions);
  const list = data ?? [];
  const failed = !data && sessions.isError;
  const recs = useShownData(recordings);
  closeWhenRefused(sessions, confirm !== null, () => setConfirm(null));

  async function endSession(id: string) {
    setError(undefined);
    try {
      await end.mutateAsync(id);
      notify(t("runners.terminalSessionEnded"));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(null);
    }
  }

  return (
    <Card flat title={t("runners.terminalSessions")} className="page-section">
      <FormAlert message={error} />
      {failed ? (
        <ErrorState message={errorMessage(t, sessions.error)} onRetry={() => void sessions.refetch()} />
      ) : list.length === 0 ? (
        <p className="muted">{t("runners.terminalNoSessions")}</p>
      ) : (
        <ul className="terminal-sessions">
          {list.map((s) => (
            <li key={s.id}>
              <span>
                {t("runners.terminalSessionLine", {
                  login: s.login,
                  ip: s.ip,
                  date: formatDateTime(s.openedAt, i18n.language),
                  out: formatBytes(s.bytesOut, i18n.language),
                })}
              </span>{" "}
              <Button variant="danger" onClick={() => setConfirm(s.id)}>
                {t("runners.terminalEnd")}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {recs?.enabled && (
        <>
          <h3>{t("runners.terminalRecordings")}</h3>
          <p className="muted">{t("runners.terminalRecordingsHint")}</p>
          {recs.recordings.length === 0 ? (
            <p className="muted">{t("runners.terminalNoRecordings")}</p>
          ) : (
            <ul>
              {recs.recordings.map((rec) => (
                <li key={rec.session}>
                  <a href={terminalRecordingURL(runner.id, rec.session)} download>
                    {t("runners.terminalRecordingLink", {
                      date: formatDateTime(rec.modifiedAt, i18n.language),
                      size: formatBytes(rec.size, i18n.language),
                    })}
                  </a>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
      {confirm && (
        <ConfirmDialog
          title={t("runners.terminalEndTitle")}
          text={t("runners.terminalEndText")}
          confirmLabel={t("runners.terminalEnd")}
          cancelLabel={t("users.cancel")}
          busy={end.isPending}
          onConfirm={() => void endSession(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
    </Card>
  );
}
