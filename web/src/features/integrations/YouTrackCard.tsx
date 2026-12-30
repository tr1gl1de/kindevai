import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { ConnectionCheck, YouTrackConnection, YouTrackLinkedProject } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { errorMessage } from "../../ui/errors";
import { FormAlert } from "../../ui/feedback";
import { TextField } from "../../ui/Field";
import { SecretField } from "../../ui/SecretField";
import { useFieldErrors } from "../../ui/form";
import { FormDialog } from "../../ui/FormDialog";
import { Intro } from "../../ui/Intro";
import { formatDateTime } from "../../ui/format";
import { Menu } from "../../ui/Menu";
import { useNotify } from "../../ui/notify";
import { useKeepFocus } from "../machines/show";
import { useSetupGuide } from "../setup/guide";
import { useCheckYouTrack, useDisconnectYouTrack, useSaveYouTrack } from "./api";
import { fieldError } from "./fieldError";
import { IntakeSettingsSection } from "./IntakeSettingsSection";
import { CHECKED } from "./status";
import { SystemCard } from "./SystemCard";
import { youtrackCheckFailure } from "./youtrackCheck";

function CheckResult({ check }: { check: ConnectionCheck }) {
  const { t, i18n } = useTranslation();
  let text: string;
  switch (check.status) {
    case "pending":
      text = t("integrations.checkPending");
      break;
    case "ok":
      text = t("integrations.checkOk", { login: check.detail ?? "" });
      break;
    case "failed":
      text = youtrackCheckFailure(t, check);
      break;
    default:
      text = t("integrations.checkNone");
  }
  return (
    <p className={check.status === "failed" ? "check-result" : "check-result muted"} aria-live="polite" aria-busy={check.status === "pending"}>
      <span>{t(`integrations.checkLabel_${check.status}`)}</span> {text}
      {check.checkedAt && check.status !== "pending" && (
        <span className="muted"> {t("integrations.checkedAt", { date: formatDateTime(check.checkedAt, i18n.language) })}</span>
      )}
    </p>
  );
}

/** KIN-589: new settings on their way, or why they were not taken; the connection above them is the one in use. */
function CandidateNotice({ candidate }: { candidate: YouTrackConnection["candidate"] }) {
  const { t } = useTranslation();
  const url = candidate?.baseUrl ?? "";
  const failed = candidate?.check.status === "failed" ? candidate.check : undefined;
  return (
    // The live region is always there, so its text is announced when it appears.
    <div aria-live="polite">
      {candidate && !failed && <p className="check-result">{t("integrations.candidatePending", { url })}</p>}
      {failed && (
        <Card tone="warn" title={t("integrations.candidateFailedTitle")} headingLevel={3} className="candidate-notice">
          <p>{failed.code === "timeout" ? t("integrations.candidateTimeout", { url }) : t("integrations.candidateReason", { url, reason: youtrackCheckFailure(t, failed) })}</p>
          <p>{t("integrations.candidateFailed")}</p>
        </Card>
      )}
    </div>
  );
}

const TOUCHED = 8;

/** Which projects a change of the connection touches. */
function TouchedProjects({ projects = [] }: { projects?: YouTrackLinkedProject[] }) {
  const { t } = useTranslation();
  const id = useId();
  if (projects.length === 0) return null;
  return (
    <div className="touched-projects">
      <p id={id}>
        <strong>{t("integrations.touchedTitle")}</strong>
      </p>
      <ul className="plain-list" aria-labelledby={id}>
        {projects.slice(0, TOUCHED).map((p) => (
          <li key={p.id}>{t("integrations.touchedProject", { project: p.name, shortName: p.shortName })}</li>
        ))}
        {projects.length > TOUCHED && <li>{t("integrations.touchedMore", { count: projects.length - TOUCHED })}</li>}
      </ul>
    </div>
  );
}

/** YouTrack: the connection, its test and how its issues become tasks. A platform on its own board does not need it. */
export function YouTrackCard({ connection }: { connection: YouTrackConnection | null }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const guide = useSetupGuide();
  const check = useCheckYouTrack();
  const disconnect = useDisconnectYouTrack();
  const [editing, setEditing] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const failed = check.error ?? disconnect.error;
  useKeepFocus(connection ? "connected" : "none"); // "…" leaves with the connection

  return (
    <SystemCard
      id="youtrack-title"
      title={t("integrations.youtrack")}
      about={t("integrations.youtrackAbout")}
      status={connection ? CHECKED[connection.check.status] : !guide.data ? "unknown" : guide.data.usesYouTrack ? "missing" : "unused"}
      actions={
        <>
          {connection && (
            <Button size="sm" onClick={() => check.mutate()} disabled={check.isPending || connection.check.status === "pending"}>
              {t("integrations.check")}
            </Button>
          )}
          <Button size="sm" aria-label={t("integrations.setUpNamed", { name: "YouTrack" })} onClick={() => setEditing(true)}>
            {t("integrations.setUp")}
          </Button>
          {connection && (
            <Menu
              label={t("integrations.moreFor", { name: "YouTrack" })}
              items={[{ id: "disconnect", label: t("integrations.disconnect"), danger: true, onSelect: () => setConfirm(true) }]}
            />
          )}
        </>
      }
    >
      <FormAlert message={failed ? errorMessage(t, failed) : undefined} />
      {connection && (
        <>
          <p className="system-address">{connection.baseUrl}</p>
          <CheckResult check={connection.check} />
          <CandidateNotice candidate={connection.candidate} />
          <IntakeSettingsSection check={connection.check.status} />
        </>
      )}
      {editing && <YouTrackForm connection={connection} onDone={() => setEditing(false)} />}
      {confirm && (
        <ConfirmDialog
          title={t("integrations.disconnectTitle")}
          text={t("integrations.disconnectText")}
          confirmLabel={t("integrations.disconnect")}
          cancelLabel={t("users.cancel")}
          busy={disconnect.isPending}
          onConfirm={() => disconnect.mutate(undefined, { onSuccess: () => notify(t("integrations.disconnected")), onSettled: () => setConfirm(false) })}
          onCancel={() => setConfirm(false)}
        >
          <TouchedProjects projects={connection?.projects} />
        </ConfirmDialog>
      )}
    </SystemCard>
  );
}

const ytFields = ["baseUrl", "token"] as const;

/** The address and the token, which is write-only: a saved one is never shown. */
function YouTrackForm({ connection, onDone }: { connection: YouTrackConnection | null; onDone: () => void }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const save = useSaveYouTrack();
  const { errors, show, clear, register, count } = useFieldErrors(ytFields);
  const [baseUrl, setBaseUrl] = useState(connection?.baseUrl ?? "");
  const [token, setToken] = useState("");
  const [formError, setFormError] = useState<string>();

  async function submit() {
    setFormError(undefined);
    const missing: Partial<Record<(typeof ytFields)[number], string>> = {};
    if (!baseUrl.trim()) missing.baseUrl = t("form.enter.baseUrl");
    if (!connection && !token.trim()) missing.token = t("form.enter.youtrackToken");
    if (Object.keys(missing).length) {
      show(missing);
      return;
    }
    try {
      const saved = await save.mutateAsync({ baseUrl: baseUrl.trim(), token: token.trim() });
      save.reset(); // drop the request (with the token) from the mutation cache
      notify(t(saved.candidate ? "integrations.candidateSent" : saved.check.status === "none" ? "integrations.savedUntested" : "integrations.saved"));
      onDone();
    } catch (err) {
      save.reset();
      if (isApiError(err, "validation") && (err.field === "baseUrl" || err.field === "token")) show({ [err.field]: fieldError(t, err.detail, err.field === "token" ? "youtrackToken" : "baseUrl") });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={t("integrations.youtrackForm")}
      saveLabel={t("integrations.save")}
      dirty={token !== "" || baseUrl !== (connection?.baseUrl ?? "")}
      saving={save.isPending}
      error={count ? t("form.summary", { count }) : formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      {connection && (
        <>
          <Intro text={`${t("integrations.changeHint")} ${t("integrations.changeConsequence")}`} more={t("integrations.changeHintMore")} />
          <TouchedProjects projects={connection.projects} />
        </>
      )}
      <TextField
        ref={register("baseUrl")}
        label={t("integrations.baseUrl")}
        hint={t("integrations.baseUrlHint")}
        error={errors.baseUrl}
        measure="full"
        type="url"
        inputMode="url"
        autoComplete="url"
        autoCapitalize="none"
        spellCheck={false}
        value={baseUrl}
        onChange={(e) => {
          setBaseUrl(e.target.value);
          clear("baseUrl");
        }}
      />
      <SecretField
        ref={register("token")}
        label={t("integrations.token")}
        hint={
          connection?.token.set
            ? t("integrations.tokenSet", { date: connection.token.updatedAt ? formatDateTime(connection.token.updatedAt, i18n.language) : "" })
            : t("integrations.tokenHint")
        }
        keepHint
        error={errors.token}
        measure="full"
        value={token}
        onChange={(e) => {
          setToken(e.target.value);
          clear("token");
        }}
      />
    </FormDialog>
  );
}
