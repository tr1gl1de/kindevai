import type { TFunction } from "i18next";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { ConnectionCheck, GitHubApp } from "../../api/types";
import { Button } from "../../ui/Button";
import { Command } from "../../ui/Command";
import { CopyButton } from "../../ui/CopyButton";
import { ExternalLink } from "../../ui/ExternalLink";
import { TextAreaField, TextField } from "../../ui/Field";
import { SecretField } from "../../ui/SecretField";
import { FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { FormDialog } from "../../ui/FormDialog";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useGitHubManifest, useSaveGitHub } from "./api";
import { fieldError } from "./fieldError";
import { AppInstallations, CreateApp, FlowNotice } from "./GitHubConnect";
import { generateSecret } from "./secret";
import { Disclosure } from "../../ui/Disclosure";
import "./integrations.css";

/** Failure codes of the GitHub client with their own message; others read as "unknown". */
const refusedSteps = ["installation", "token", "repository", "rules", "branch"] as const;
const knownCodes = [
  "unauthorized",
  "forbidden",
  "plan_limit",
  "not_found",
  "not_installed",
  "unreachable",
  "redirected",
  "replaced",
  "archived",
  "suspended",
  "unexpected_status",
  "rate_limited",
  "unavailable",
  "unprocessable",
  "permission_missing",
  "bad_response",
  "too_large",
  "bad_key",
  "timeout",
  "not_configured",
];

/** Text of a GitHub check or repository read failure. */
export function githubFailure(t: TFunction, check: ConnectionCheck): string {
  const code = check.code ?? "unknown";
  if (code === "renamed") return check.detail ? t("github.code_renamedTo", { repo: check.detail }) : t("github.code_renamed"); // KIN-362
  let text = t(`github.code_${knownCodes.includes(code) ? code : "unknown"}` as "github.code_unknown");
  if (check.detail && code !== "not_installed") {
    // "HTTP 403, step: rules": which step of reading a repository GitHub refused (KIN-319).
    const [, reason = check.detail, step = ""] = /^(.*), step: (\w+)$/.exec(check.detail) ?? [];
    const at = refusedSteps.find((s) => s === step);
    text += ` (${reason}${at ? `; ${t(`github.step_${at}`)}` : ""})`;
  }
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
      text = t("github.checkNone");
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

/** How to create the App, where it is done: on GitHub (webhook URL, minimal permissions, events, the key), then here. */
function SetupGuide() {
  const { t } = useTranslation();
  const webhookUrl = `${window.location.origin}/api/webhooks/github`;
  return (
    <Disclosure variant="section" className="github-guide" title={t("github.guideTitle")}>
      <p>
        <strong>{t("github.guideOnGitHub")}</strong>{" "}
        <ExternalLink href="https://github.com/settings/apps">{t("github.privateKeyLink")}</ExternalLink>
      </p>
      <p className="muted small">{t("github.privateKeyOrg")}</p>
      <ol>
        <li>{t("github.guideCreate")}</li>
        <li>
          {t("github.guideWebhook")}
          <Command command={webhookUrl} copyLabel={t("users.copy")} failedHint={t("github.webhookUrlCopy")} />
        </li>
        <li>
          {t("github.guidePermissions")}
          <ul>
            <li>{t("github.permContents")}</li>
            <li>{t("github.permPullRequests")}</li>
            <li>{t("github.permChecks")}</li>
            <li>{t("github.permStatuses")}</li>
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
      </ol>
      <p>
        <strong>{t("github.guideHere")}</strong>
      </p>
      <ol start={9}>
        <li>{t("github.guideConnect")}</li>
        <li>{t("github.guideRepo")}</li>
        <li>{t("github.guideRuleset")}</li>
      </ol>
    </Disclosure>
  );
}

const ghFields = ["appId", "privateKey", "webhookSecret"] as const;

/** The connected App: the last test, the last webhook, where it is installed and which repositories it reaches (`fold`: behind a toggle while nothing is left to do there). */
export function GitHubAppStatus({ app, fold }: { app: GitHubApp; fold?: boolean }) {
  const { t, i18n } = useTranslation();
  return (
    <>
      <p className="muted">{t("github.connected", { id: app.appId })}</p>
      <AppCheck check={app.check} />
      <p className="muted">
        {app.lastDeliveryAt
          ? t("github.lastDelivery", { event: app.lastEvent ?? "", date: formatDateTime(app.lastDeliveryAt, i18n.language) })
          : app.webhookSecret.set
            ? t("github.noDelivery")
            : t("githubConnect.withoutWebhook")}
      </p>
      <AppInstallations app={app} fold={fold} />
    </>
  );
}

/**
 * The setup guide's way to connect an App (KIN-146): one click creates it on GitHub (KIN-280), by hand (always possible)
 * takes its three values. The Integrations page opens the same two from GitHubCard.
 */
export function GitHubSettings() {
  const { t } = useTranslation();
  const manifest = useGitHubManifest();
  const m = manifest.data;
  const manual = (
    <>
      <SetupGuide />
      <ManualForm app={null} />
    </>
  );
  return (
    <>
      {m && <FlowNotice flow={m.flow} />}
      {m?.reason && <p className="muted">{t(`githubConnect.unavailable_${m.reason}`)}</p>}
      {m?.available && m.flow?.status !== "exchanging" && <CreateApp manifest={m} app={null} />}
      {manifest.isError || (m && !m.available) ? (
        manual
      ) : (
        <Disclosure className="github-way" title={t("githubConnect.manualSummary")}>
          {manual}
        </Disclosure>
      )}
    </>
  );
}

/** The App's three values, write-only; with `onDone` in a dialog, after the steps that say where to find them. */
export function ManualForm({ app, onDone }: { app: GitHubApp | null; onDone?: () => void }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const save = useSaveGitHub();
  const { errors, show, clear, register, count } = useFieldErrors(ghFields);
  const [appId, setAppId] = useState(app ? String(app.appId) : "");
  const [privateKey, setPrivateKey] = useState("");
  const [webhookSecret, setWebhookSecret] = useState("");
  const [generated, setGenerated] = useState(false);
  const [formError, setFormError] = useState<string>();

  async function submit() {
    setFormError(undefined);
    const missing: Partial<Record<(typeof ghFields)[number], string>> = {};
    if (!appId.trim()) missing.appId = t("form.enter.appId");
    if (!app && !privateKey.trim()) missing.privateKey = t("form.enter.privateKey");
    if (!app && !webhookSecret.trim()) missing.webhookSecret = t("form.enter.webhookSecret");
    if (Object.keys(missing).length) {
      show(missing);
      return;
    }
    try {
      const saved = await save.mutateAsync({ appId: appId.trim(), privateKey: privateKey.trim(), webhookSecret: webhookSecret.trim() });
      setPrivateKey("");
      setWebhookSecret("");
      setGenerated(false);
      save.reset(); // drop the request (with the key) from the mutation cache
      notify(t(saved.candidate ? "githubCandidate.sent" : saved.check.status === "none" ? "github.savedUntested" : "github.saved"));
      onDone?.();
    } catch (err) {
      save.reset();
      const f = isApiError(err) ? err.field : undefined;
      if (isApiError(err, "validation") && (f === "appId" || f === "privateKey" || f === "webhookSecret")) show({ [f]: fieldError(t, err.detail, f) });
      else setFormError(errorMessage(t, err));
    }
  }

  const setHint = (meta: GitHubApp["privateKey"] | undefined, unset: string) =>
    meta?.set ? t("github.secretSet", { date: meta.updatedAt ? formatDateTime(meta.updatedAt, i18n.language) : "" }) : unset;

  const error = count ? t("form.summary", { count }) : formError;
  const otherApp = !!app && appId.trim() !== "" && appId.trim() !== String(app.appId);
  const fields = (
    <>
      {app && (
        <p className="muted">
          {t("githubCandidate.changeHint")} {t("githubCandidate.changeAccess")}
        </p>
      )}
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
            {app?.privateKey.set && !otherApp && <>{setHint(app.privateKey, "")} </>}
            {t("github.privateKeyHint")}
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
      <SecretField
        ref={register("webhookSecret")}
        label={t("github.webhookSecret")}
        hint={generated ? t("github.generatedSecret") : otherApp ? t("githubCandidate.otherWebhookSecret") : setHint(app?.webhookSecret, t("github.webhookSecretHint"))}
        keepHint
        error={errors.webhookSecret}
        revealed={generated}
        value={webhookSecret}
        onChange={(e) => {
          setWebhookSecret(e.target.value);
          setGenerated(false);
          clear("webhookSecret");
        }}
      />
      <div className="form-actions">
        <Button
          onClick={() => {
            setWebhookSecret(generateSecret());
            setGenerated(true);
            clear("webhookSecret");
          }}
        >
          {t("intake.generateSecret")}
        </Button>
        {generated && webhookSecret && <CopyButton text={webhookSecret} failedHint={t("github.generatedSecret")} />}
      </div>
    </>
  );
  if (onDone) {
    return (
      <FormDialog
        title={app ? t("githubConnect.credentialsSummary") : t("githubConnect.manualSummary")}
        saveLabel={t("github.save")}
        dirty={appId !== (app ? String(app.appId) : "") || privateKey !== "" || webhookSecret !== ""}
        saving={save.isPending}
        error={error}
        onSubmit={() => void submit()}
        onClose={onDone}
      >
        <SetupGuide />
        {fields}
      </FormDialog>
    );
  }
  return (
    <form
      noValidate
      onSubmit={(ev) => {
        ev.preventDefault();
        void submit();
      }}
      aria-label={t("github.form")}
      className="card form-card"
    >
      <FormAlert message={error} />
      {fields}
      <div className="form-actions">
        <Button type="submit" variant="primary" loading={save.isPending} loadingText={t("form.submitting")}>
          {t("github.save")}
        </Button>
      </div>
    </form>
  );
}
