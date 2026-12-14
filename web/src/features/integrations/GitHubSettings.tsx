import type { TFunction } from "i18next";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { ConnectionCheck, GitHubApp } from "../../api/types";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { TextAreaField, TextField } from "../../ui/Field";
import { FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useCheckGitHub, useDisconnectGitHub, useGitHubManifest, useSaveGitHub } from "./api";
import { fieldError } from "./fieldError";
import { AppInstallations, CreateApp, FlowNotice } from "./GitHubConnect";
import "./integrations.css";

/** Failure codes of the GitHub client with their own message; others read as "unknown". */
const knownCodes = [
  "unauthorized",
  "forbidden",
  "plan_limit",
  "not_found",
  "not_installed",
  "unreachable",
  "redirected",
  "unexpected_status",
  "rate_limited",
  "unavailable",
  "unprocessable",
  "permission_missing",
  "bad_response",
  "bad_key",
  "timeout",
  "not_configured",
];

/** Text of a GitHub check or repository read failure. */
export function githubFailure(t: TFunction, check: ConnectionCheck): string {
  const code = check.code ?? "unknown";
  let text = t(`github.code_${knownCodes.includes(code) ? code : "unknown"}` as "github.code_unknown");
  if (check.detail && code !== "not_installed") text += ` (${check.detail})`;
  return text;
}

function AppCheck({ check }: { check: ConnectionCheck }) {
  const { t, i18n } = useTranslation();
  let text: string;
  switch (check.status) {
    case "pending":
      text = t("github.checkPending");
      break;
    case "ok":
      text = t("github.checkOk", { slug: check.detail ?? "" });
      break;
    case "failed":
      text = githubFailure(t, check);
      break;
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

/** How to create the App: webhook URL, minimal permissions and events. */
function SetupGuide() {
  const { t } = useTranslation();
  const webhookUrl = `${window.location.origin}/api/webhooks/github`;
  return (
    <details className="card">
      <summary>{t("github.guideTitle")}</summary>
      <ol>
        <li>{t("github.guideCreate")}</li>
        <li>
          {t("github.guideWebhook")} <span className="code-value">{webhookUrl}</span>
        </li>
        <li>
          {t("github.guidePermissions")}
          <ul>
            <li>{t("github.permContents")}</li>
            <li>{t("github.permPullRequests")}</li>
            <li>{t("github.permChecks")}</li>
            <li>{t("github.permMetadata")}</li>
            <li>{t("github.permAdministration")}</li>
          </ul>
          {t("github.permNot")}
        </li>
        <li>{t("github.guideEvents")}</li>
        <li>{t("github.guideFinish")}</li>
        <li>{t("github.guideKey")}</li>
        <li>{t("github.guideAppId")}</li>
        <li>{t("github.guideInstall")}</li>
        <li>{t("github.guideConnect")}</li>
        <li>{t("github.guideRepo")}</li>
        <li>{t("github.guideRuleset")}</li>
      </ol>
    </details>
  );
}

const ghFields = ["appId", "privateKey", "webhookSecret"] as const;

/** The connected App: the last test, the last webhook, where it is installed and which repositories it reaches. */
export function GitHubAppStatus({ app }: { app: GitHubApp }) {
  const { t, i18n } = useTranslation();
  return (
    <>
      <p>{t("github.connected", { id: app.appId })}</p>
      <AppCheck check={app.check} />
      <p className="muted">
        {app.lastDeliveryAt
          ? t("github.lastDelivery", { event: app.lastEvent ?? "", date: formatDateTime(app.lastDeliveryAt, i18n.language) })
          : app.webhookSecret.set
            ? t("github.noDelivery")
            : t("githubConnect.withoutWebhook")}
      </p>
      <AppInstallations app={app} />
    </>
  );
}

/** Tests and disconnects the connected App. */
function AppActions({ app }: { app: GitHubApp }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const check = useCheckGitHub();
  const disconnect = useDisconnectGitHub();
  const [confirm, setConfirm] = useState(false);
  const failed = check.error ?? disconnect.error;

  function doDisconnect() {
    disconnect.mutate(undefined, { onSuccess: () => notify(t("github.disconnected")), onSettled: () => setConfirm(false) });
  }

  return (
    <>
      <FormAlert message={failed ? errorMessage(t, failed) : undefined} />
      <div className="form-actions github-actions">
        <Button onClick={() => check.mutate()} disabled={check.isPending || app.check.status === "pending"}>
          {t("github.check")}
        </Button>
        <Button variant="ghost" onClick={() => setConfirm(true)}>
          {t("integrations.disconnect")}
        </Button>
      </div>
      {confirm && (
        <ConfirmDialog
          title={t("github.disconnectTitle")}
          text={t("github.disconnectText")}
          confirmLabel={t("integrations.disconnect")}
          cancelLabel={t("users.cancel")}
          busy={disconnect.isPending}
          onConfirm={doDisconnect}
          onCancel={() => setConfirm(false)}
        />
      )}
    </>
  );
}

/**
 * Owner-only: the installation's GitHub App. One click creates it on GitHub (KIN-280); by hand (always possible) takes
 * the App ID, private key and webhook secret (write-only credentials).
 */
export function GitHubSettings({ app }: { app: GitHubApp | null }) {
  const { t } = useTranslation();
  const manifest = useGitHubManifest();
  const m = manifest.data;
  const oneClick = !!m?.available && m.flow?.status !== "exchanging";
  return (
    <>
      {app ? (
        <>
          <GitHubAppStatus app={app} />
          <AppActions app={app} />
        </>
      ) : (
        <p>
          <strong>{t("github.notConfigured")}</strong>
        </p>
      )}
      {m && <FlowNotice flow={m.flow} />}
      {m?.reason && <p className="muted">{t(`githubConnect.unavailable_${m.reason}`)}</p>}
      {oneClick && !app && <CreateApp manifest={m} app={null} />}
      <ManualApp app={app} open={!app && (manifest.isError || (!!m && !m.available))} />
      {oneClick && app && (
        <details className="github-way">
          <summary>{t("githubConnect.replaceSummary")}</summary>
          <CreateApp manifest={m} app={app} />
        </details>
      )}
    </>
  );
}

/** The manual way: the step-by-step guide and the form for the App's three values. */
function ManualApp({ app, open }: { app: GitHubApp | null; open: boolean }) {
  const { t } = useTranslation();
  const body = (
    <>
      <SetupGuide />
      <ManualForm app={app} />
    </>
  );
  if (open) return body;
  return (
    <details className="github-way">
      <summary>{app ? t("githubConnect.credentialsSummary") : t("githubConnect.manualSummary")}</summary>
      {body}
    </details>
  );
}

function ManualForm({ app }: { app: GitHubApp | null }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const save = useSaveGitHub();
  const { errors, show, clear, register, count } = useFieldErrors(ghFields);
  const [appId, setAppId] = useState(app ? String(app.appId) : "");
  const [privateKey, setPrivateKey] = useState("");
  const [webhookSecret, setWebhookSecret] = useState("");
  const [formError, setFormError] = useState<string>();

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    const missing: Partial<Record<(typeof ghFields)[number], string>> = {};
    if (!appId.trim()) missing.appId = t("form.required");
    if (!app && !privateKey.trim()) missing.privateKey = t("form.required");
    if (!app && !webhookSecret.trim()) missing.webhookSecret = t("form.required");
    if (Object.keys(missing).length) {
      show(missing);
      return;
    }
    try {
      await save.mutateAsync({ appId: appId.trim(), privateKey: privateKey.trim(), webhookSecret: webhookSecret.trim() });
      setPrivateKey("");
      setWebhookSecret("");
      save.reset(); // drop the request (with the key) from the mutation cache
      notify(t("github.saved"));
    } catch (err) {
      save.reset();
      const f = isApiError(err) ? err.field : undefined;
      if (isApiError(err, "validation") && (f === "appId" || f === "privateKey" || f === "webhookSecret")) show({ [f]: fieldError(t, err.detail) });
      else setFormError(errorMessage(t, err));
    }
  }

  const setHint = (meta: GitHubApp["privateKey"] | undefined, unset: string) =>
    meta?.set ? t("github.secretSet", { date: meta.updatedAt ? formatDateTime(meta.updatedAt, i18n.language) : "" }) : unset;

  return (
    <>
      <form noValidate onSubmit={onSubmit} aria-label={t("github.form")} className="card form-card">
        <FormAlert message={count ? t("form.summary", { count }) : formError} />
        <TextField
          ref={register("appId")}
          label={t("github.appId")}
          hint={t("github.appIdHint")}
          error={errors.appId}
          inputMode="numeric"
          autoComplete="off"
          value={appId}
          onChange={(e) => {
            setAppId(e.target.value);
            clear("appId");
          }}
        />
        <TextAreaField
          ref={register("privateKey")}
          label={t("github.privateKey")}
          className="code-value"
          hint={
            <>
              {app?.privateKey.set && <>{setHint(app.privateKey, "")} </>}
              {t("github.privateKeyHint")}{" "}
              <a href="https://github.com/settings/apps" target="_blank" rel="noopener noreferrer">
                {t("github.privateKeyLink")}
              </a>
              . {t("github.privateKeyOrg")}
            </>
          }
          keepHint
          error={errors.privateKey}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          rows={4}
          value={privateKey}
          onChange={(e) => {
            setPrivateKey(e.target.value);
            clear("privateKey");
          }}
        />
        <TextField
          ref={register("webhookSecret")}
          label={t("github.webhookSecret")}
          hint={setHint(app?.webhookSecret, t("github.webhookSecretHint"))}
          keepHint
          error={errors.webhookSecret}
          type="password"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          value={webhookSecret}
          onChange={(e) => {
            setWebhookSecret(e.target.value);
            clear("webhookSecret");
          }}
        />
        <div className="form-actions">
          <button type="submit" className="button primary" disabled={save.isPending}>
            {save.isPending ? t("form.submitting") : t("github.save")}
          </button>
        </div>
      </form>
    </>
  );
}
