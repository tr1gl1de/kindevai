import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { ConnectionCheck, YouTrackConnection } from "../../api/types";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { errorMessage } from "../../ui/errors";
import { FormAlert } from "../../ui/feedback";
import { TextField } from "../../ui/Field";
import { useFieldErrors } from "../../ui/form";
import { FormDialog } from "../../ui/FormDialog";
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
    case "failed": {
      const code = check.code ?? "unknown";
      const known = ["unauthorized", "not_found", "unreachable", "redirected", "unexpected_status", "bad_response", "bad_url", "timeout", "not_configured"];
      text = t(`integrations.check_${known.includes(code) ? code : "unknown"}` as "integrations.check_unknown");
      if (check.detail) text += ` (${check.detail})`;
      break;
    }
    default:
      text = t("integrations.checkNone");
  }
  return (
    <p className="check-result" aria-live="polite" aria-busy={check.status === "pending"}>
      <strong>{t(`integrations.checkLabel_${check.status}`)}</strong> {text}
      {check.checkedAt && check.status !== "pending" && (
        <span className="muted"> {t("integrations.checkedAt", { date: formatDateTime(check.checkedAt, i18n.language) })}</span>
      )}
    </p>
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
          <IntakeSettingsSection />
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
        />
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
    if (!baseUrl.trim()) missing.baseUrl = t("form.required");
    if (!connection && !token.trim()) missing.token = t("form.required");
    if (Object.keys(missing).length) {
      show(missing);
      return;
    }
    try {
      await save.mutateAsync({ baseUrl: baseUrl.trim(), token: token.trim() });
      save.reset(); // drop the request (with the token) from the mutation cache
      notify(t("integrations.saved"));
      onDone();
    } catch (err) {
      save.reset();
      if (isApiError(err, "validation") && (err.field === "baseUrl" || err.field === "token")) show({ [err.field]: fieldError(t, err.detail) });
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
      <TextField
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
        type="password"
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        value={token}
        onChange={(e) => {
          setToken(e.target.value);
          clear("token");
        }}
      />
    </FormDialog>
  );
}
