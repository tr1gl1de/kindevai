import { useCallback, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { isApiError } from "../../api/client";
import type { AccountSession } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { RelativeTime } from "../../ui/RelativeTime";
import { useNotify } from "../../ui/notify";
import { useAccountSessions, useRevokeOtherSessions, useRevokeSession } from "./sessionsApi";
import { StepUpDialog } from "./StepUpDialog";

const MOBILE = new Set(["iOS", "iPadOS", "Android"]);

/** "Firefox on Linux", from what the server guessed of the User-Agent (browser and OS names are not translated). */
export function sessionName(t: TFunction, s: Pick<AccountSession, "browser" | "os">): string {
  if (s.browser && s.os) return t("security.sessions.browserOn", { browser: s.browser, os: s.os });
  if (s.browser) return t("security.sessions.browserOnly", { browser: s.browser });
  if (s.os) return t("security.sessions.osOnly", { os: s.os });
  return t("security.sessions.unknownDevice");
}

type Dialog = { kind: "one"; session: AccountSession } | { kind: "others"; count: number };

/**
 * Account → Security → Active sessions (KIN-176): every live session of the account with how it signed in, when,
 * the browser and its network (never the full address), the current one marked. Other sessions can be signed out one
 * by one or all at once; the current one only by logging out. From the Telegram Mini App the server asks for a
 * step-up first (403 step_up_required) and the action is repeated after it.
 */
export function SessionsSection() {
  const { t } = useTranslation();
  const notify = useNotify();
  const list = useAccountSessions();
  const revoke = useRevokeSession();
  const revokeOthers = useRevokeOtherSessions();
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [stepUp, setStepUp] = useState<{ scope: string; then: Dialog } | null>(null);
  const [error, setError] = useState<string>();
  const listRef = useRef<HTMLUListElement>(null);
  const closeDialog = useCallback(() => setDialog(null), []);
  const closeStepUp = useCallback(() => setStepUp(null), []);

  async function run(d: Dialog) {
    setError(undefined);
    try {
      if (d.kind === "one") {
        await revoke.mutateAsync(d.session.id);
        notify(t("security.sessions.signedOut", { name: sessionName(t, d.session) }));
      } else {
        const { revoked } = await revokeOthers.mutateAsync();
        notify(t("security.sessions.signedOutOthers", { count: revoked }));
      }
    } catch (err) {
      if (isApiError(err, "step_up_required")) {
        setStepUp({ scope: typeof err.body?.scope === "string" ? err.body.scope : "sessions:revoke", then: d });
        return;
      }
      if (isApiError(err, "not_found")) notify(t("security.sessions.alreadyGone"));
      else setError(errorMessage(t, err));
    }
    // The row (the dialog's opener) may be gone: continue from the list.
    listRef.current?.focus();
  }

  function onConfirm() {
    if (!dialog || revoke.isPending || revokeOthers.isPending) return; // a double Enter sends once
    const d = dialog;
    setDialog(null);
    void run(d);
  }

  let body;
  let others: AccountSession[] = [];
  if (list.isPending) body = <Loading />;
  else if (list.isError) body = <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />;
  else {
    const sessions = list.data.sessions;
    others = sessions.filter((s) => !s.current);
    body = (
      <>
        <ul className="session-list" aria-label={t("security.sessions.listLabel")} ref={listRef} tabIndex={-1}>
          {sessions.map((s) => (
            <SessionRow key={s.id} session={s} onSignOut={() => setDialog({ kind: "one", session: s })} />
          ))}
        </ul>
        {others.length === 0 && <p className="muted session-only">{t("security.sessions.onlyThis")}</p>}
        <p className="session-hint">{t("security.sessions.networkHint")}</p>
      </>
    );
  }

  const othersButton =
    others.length > 0 ? (
      <Button variant="danger" size="sm" onClick={() => setDialog({ kind: "others", count: others.length })}>
        {t("security.sessions.signOutOthers")}
      </Button>
    ) : null;

  return (
    <Card title={t("security.sessions.title")} actions={othersButton} className="security-section">
      <p className="muted">{t("security.sessions.intro")}</p>
      <FormAlert message={error} />
      {body}
      {dialog?.kind === "one" && (
        <ConfirmDialog
          title={t("security.sessions.signOutTitle", { name: sessionName(t, dialog.session) })}
          text={t("security.sessions.signOutText")}
          confirmLabel={t("security.sessions.signOut")}
          cancelLabel={t("security.sessions.keep")}
          busy={revoke.isPending}
          onConfirm={onConfirm}
          onCancel={closeDialog}
        />
      )}
      {dialog?.kind === "others" && (
        <ConfirmDialog
          title={t("security.sessions.signOutOthersTitle")}
          text={t("security.sessions.signOutOthersText", { count: dialog.count })}
          confirmLabel={t("security.sessions.signOutOthers")}
          cancelLabel={t("security.sessions.keep")}
          busy={revokeOthers.isPending}
          onConfirm={onConfirm}
          onCancel={closeDialog}
        />
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("security.sessions.confirmAction")}
          onCancel={closeStepUp}
          onGranted={() => {
            const s = stepUp;
            setStepUp(null);
            void run(s.then);
          }}
        />
      )}
    </Card>
  );
}

function SessionRow({ session: s, onSignOut }: { session: AccountSession; onSignOut: () => void }) {
  const { t, i18n } = useTranslation();
  const name = sessionName(t, s);
  return (
    <li className={`session-item${s.current ? " is-current" : ""}`}>
      <span className="session-glyph" aria-hidden="true">
        {MOBILE.has(s.os) ? <PhoneIcon /> : <ComputerIcon />}
      </span>
      <div className="session-main">
        <div className="session-title">
          <span className="session-name">{name}</span>
          {s.current && <Badge tone="success">{t("security.sessions.current")}</Badge>}
          <Badge>{t(`security.sessions.via_${s.via}`)}</Badge>
        </div>
        <p className="session-meta">
          {t("security.sessions.signedIn", { date: formatDateTime(s.createdAt, i18n.language) })}
          {" · "}
          {s.current ? (
            t("security.sessions.activeNow")
          ) : (
            <>
              {t("security.sessions.lastActive")} <RelativeTime iso={s.lastSeenAt} />
            </>
          )}
          {s.network && (
            <>
              {" · "}
              <span className="session-network">{t("security.sessions.network", { network: s.network })}</span>
            </>
          )}
        </p>
      </div>
      {!s.current && (
        <div className="session-actions">
          <Button size="sm" variant="danger" aria-label={t("security.sessions.signOutLabel", { name })} onClick={onSignOut}>
            {t("security.sessions.signOut")}
          </Button>
        </div>
      )}
    </li>
  );
}

function ComputerIcon() {
  return (
    <svg viewBox="0 0 24 24" width="20" height="20" focusable="false">
      <rect x="3" y="4" width="18" height="12" rx="2" fill="none" stroke="currentColor" strokeWidth="2" />
      <path d="M8 20h8m-4-4v4" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
    </svg>
  );
}

function PhoneIcon() {
  return (
    <svg viewBox="0 0 24 24" width="20" height="20" focusable="false">
      <rect x="6" y="2" width="12" height="20" rx="2.5" fill="none" stroke="currentColor" strokeWidth="2" />
      <path d="M11 18h2" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
    </svg>
  );
}
