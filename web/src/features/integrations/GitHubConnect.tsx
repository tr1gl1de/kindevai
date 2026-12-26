import { useEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import { isApiError } from "../../api/client";
import type { GitHubApp, GitHubManifest } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Checkbox, Radio, RadioGroup } from "../../ui/Choice";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { ExternalLink } from "../../ui/ExternalLink";
import { errorMessage } from "../../ui/errors";
import { TextField } from "../../ui/Field";
import { FormAlert } from "../../ui/feedback";
import { useFieldErrors } from "../../ui/form";
import { successIcon } from "../../ui/icons";
import { useInMiniApp } from "../telegram/TelegramContext";
import { useCancelGitHubManifest, useCheckGitHub, useReachableRepositories, useStartGitHubManifest } from "./api";
import { fieldError } from "./fieldError";
import { leaveTo, rememberStart } from "./leave";
import { RunnerRightSteps, withoutRunners } from "./RunnerRight";
import { incomplete } from "./status";
import { Disclosure } from "../../ui/Disclosure";

/** Failure codes of a one-click attempt with their own message. */
const flowCodes = ["expired", "code_refused", "unreachable", "bad_response", "app_changed"] as const;

/** Where a one-click attempt stands: unfinished on GitHub, being connected, or failed (with what to do). */
export function FlowNotice({ flow }: { flow: GitHubManifest["flow"] }) {
  const { t } = useTranslation();
  const cancel = useCancelGitHubManifest();
  // The live region is always there, so its text is announced when it appears.
  if (!flow || flow.status === "done" || flow.status === "exchanging") {
    return <div aria-live="polite">{flow?.status === "exchanging" && <p className="check-result">{t("githubConnect.exchanging")}</p>}</div>;
  }
  const code = flowCodes.find((c) => c === flow.code);
  const text = flow.status === "open" ? t("githubConnect.unfinished") : code ? t(`githubConnect.fail_${code}`) : t("githubConnect.fail_unknown");
  return (
    <Card tone="warn" className="github-notice">
      <p>{text}</p>
      <Button size="sm" loading={cancel.isPending} onClick={() => cancel.mutate()}>
        {t("githubConnect.dismiss")}
      </Button>
      <FormAlert message={cancel.isError ? errorMessage(t, cancel.error) : undefined} />
    </Card>
  );
}

/**
 * Creates the GitHub App in one click: GitHub opens with the name, addresses and permissions filled in, the Owner
 * confirms there and comes back with the App connected. With a connected App it replaces that one, after a warning.
 */
export function CreateApp({ manifest, app }: { manifest: GitHubManifest; app: GitHubApp | null }) {
  const { t, i18n } = useTranslation();
  const { pathname } = useLocation();
  const start = useStartGitHubManifest();
  const { errors, show, clear, register } = useFieldErrors(["organization"] as const);
  const [account, setAccount] = useState<"personal" | "organization">("personal");
  const [organization, setOrganization] = useState("");
  // Only GitHub runners need it, so it is asked for on request (KIN-589); an App that has it is replaced by one that has it.
  const [administration, setAdministration] = useState(() => !!app?.installations?.some((i) => i.runners));
  const [webhook, setWebhook] = useState(manifest.webhook);
  const [confirm, setConfirm] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const [error, setError] = useState<string>();
  const miniApp = useInMiniApp();

  // Back from GitHub into the browser's page cache: the button works again.
  useEffect(() => {
    const onShow = () => setLeaving(false);
    window.addEventListener("pageshow", onShow);
    return () => window.removeEventListener("pageshow", onShow);
  }, []);

  if (miniApp) return <p className="muted">{t("githubConnect.openInBrowser")}</p>;

  async function run() {
    setError(undefined);
    setConfirm(false);
    try {
      const { path } = await start.mutateAsync({
        organization: account === "organization" ? organization.trim() : "",
        administration,
        webhook: manifest.webhook && webhook,
        replaceAppId: app?.appId ?? 0,
      });
      setLeaving(true);
      rememberStart(pathname);
      leaveTo(`${path}?lang=${i18n.language.startsWith("ru") ? "ru" : "en"}`);
    } catch (err) {
      if (isApiError(err, "validation") && err.field === "organization") show({ organization: fieldError(t, err.detail, "organization") });
      else if (isApiError(err, "github_app_connected")) setError(t("githubConnect.err_connected"));
      else if (isApiError(err, "manifest_busy")) setError(t("githubConnect.err_busy"));
      else setError(errorMessage(t, err));
    }
  }

  function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    if (account === "organization" && !organization.trim()) {
      show({ organization: t("form.enter.organization") });
      return;
    }
    if (app) setConfirm(true);
    else void run();
  }

  // The dialogs stay outside the form: submitting theirs would bubble into this one's onSubmit.
  return (
    <>
      <form noValidate onSubmit={onSubmit} aria-label={t("githubConnect.form")} className="card form-card github-connect">
        <p>{t("githubConnect.intro")}</p>
        <FormAlert message={error} />
        <RadioGroup legend={t("githubConnect.account")} name="github-account" value={account} onValueChange={setAccount}>
          {(["personal", "organization"] as const).map((a) => (
            <Radio key={a} value={a}>
              {t(`githubConnect.account_${a}`)}
            </Radio>
          ))}
        </RadioGroup>
        {account === "organization" && (
          <TextField
            ref={register("organization")}
            label={t("githubConnect.organization")}
            hint={t("githubConnect.organizationHint")}
            error={errors.organization}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
            value={organization}
            onChange={(e) => {
              setOrganization(e.target.value);
              clear("organization");
            }}
          />
        )}
        <Checkbox checked={administration} hint={t("githubConnect.administrationHint")} onCheckedChange={(on) => setAdministration(on)}>
          {t("githubConnect.administration")}
        </Checkbox>
        <Disclosure className="learn-more" title={t("ui.learnMore")}>
          <p className="muted">{t("githubConnect.administrationMore")}</p>
        </Disclosure>
        {manifest.webhook ? (
          <Checkbox checked={webhook} hint={t("githubConnect.webhookHint")} onCheckedChange={(on) => setWebhook(on)}>
            {t("githubConnect.webhook")}
          </Checkbox>
        ) : (
          <p className="warning">{t("githubConnect.noWebhook")}</p>
        )}
        <div className="form-actions">
          <Button type="submit" variant={app ? "secondary" : "primary"} loading={start.isPending || leaving} loadingText={t("githubConnect.leaving")}>
            {app ? t("githubConnect.replace") : t("githubConnect.connect")}
          </Button>
        </div>
        <p className="field-hint">{t("githubConnect.nameHint")}</p>
      </form>
      {confirm && app && (
        <ConfirmDialog
          title={t("githubConnect.replaceTitle", { id: app.appId })}
          text={t("githubConnect.replaceText")}
          confirmLabel={t("githubConnect.replaceConfirm")}
          cancelLabel={t("users.cancel")}
          busy={start.isPending}
          onConfirm={() => void run()}
          onCancel={() => setConfirm(false)}
        />
      )}
    </>
  );
}

/** At most one automatic check in this time; the button always checks. */
const AUTO_CHECK_MS = 15_000;

/** Looks again when the Owner comes back from GitHub (the tab becomes visible) while something is left to do there. */
export function useRecheckOnReturn(todo: boolean, check: () => void) {
  const lastAuto = useRef(0);
  const recheck = useRef(() => {});
  useEffect(() => {
    recheck.current = () => {
      // Switching tabs back and forth must not flood GitHub and the audit log.
      if (!todo || Date.now() - lastAuto.current < AUTO_CHECK_MS) return;
      lastAuto.current = Date.now();
      check();
    };
  });
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState === "visible") recheck.current();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, []);
}

/** Where to install the App on GitHub; undefined while its name is unknown. */
export const installURL = (app: { slug?: string }) => (app.slug ? `https://github.com/apps/${encodeURIComponent(app.slug)}/installations/new` : undefined);

/**
 * Where the App is installed and what it may do there: not installed yet, suspended, permissions waiting for approval,
 * and the repositories it reaches; `fold` puts them behind a toggle while nothing is left to do. Coming back from GitHub (the tab becomes visible) looks again.
 */
export function AppInstallations({ app, fold }: { app: GitHubApp; fold?: boolean }) {
  const { t } = useTranslation();
  const check = useCheckGitHub();
  const list = app.installations;
  const todo = incomplete(app);
  const busy = check.isPending || app.check.status === "pending";
  useRecheckOnReturn(todo && !busy, () => check.mutate());
  const repos = useReachableRepositories({ enabled: !!list?.length, expected: !!list?.length });

  if (!list) return null;
  const install = installURL(app);
  const again = (
    <Button loading={busy} loadingText={t("githubConnect.checking")} onClick={() => check.mutate()}>
      {t("githubConnect.checkAgain")}
    </Button>
  );
  if (list.length === 0) {
    return (
      <Card tone="warn" title={t("githubConnect.notInstalledTitle")} headingLevel={3} className="github-notice">
        <p>{t("githubConnect.notInstalledText")}</p>
        <div className="form-actions">
          {install && (
            <ExternalLink className={buttonClass("primary")} href={install}>
              {t("githubConnect.install")}
            </ExternalLink>
          )}
          {again}
        </div>
      </Card>
    );
  }
  const shown = repos.data?.slice(0, 8) ?? [];
  const body = (
    <>
      <ul className="plain-list github-accounts">
        {list.map((i) => (
          <li key={i.account}>
            <strong>{i.url ? <ExternalLink className="tap-link" href={i.url}>{i.account}</ExternalLink> : i.account}</strong>{" "}
            {i.suspended ? (
              <Badge tone="danger">{t("githubConnect.suspended")}</Badge>
            ) : i.missing.length ? (
              <Badge tone="warning">{t("githubConnect.pending")}</Badge>
            ) : (
              <Badge icon={successIcon}>{t("githubConnect.ready")}</Badge>
            )}
            {i.suspended && <p>{t("githubConnect.suspendedText")}</p>}
            {i.missing.length > 0 && (
              <p>{t("githubConnect.pendingText", { permissions: i.missing.map((p) => t(`githubConnect.perm_${p}`)).join(", ") })}</p>
            )}
            {!i.runners && !i.suspended && <p className="muted">{t("githubConnect.noRunners")}</p>}
          </li>
        ))}
      </ul>
      {withoutRunners(app).length > 0 && (
        <Disclosure title={t("githubConnect.runnersHow")}>
          <RunnerRightSteps app={app} />
        </Disclosure>
      )}
      <h4>{t("githubConnect.repositories")}</h4>
      {repos.isError && <FormAlert message={errorMessage(t, repos.error)} />}
      {repos.data?.length === 0 && <p aria-live="polite">{t("githubConnect.repositoriesReading")}</p>}
      {shown.length > 0 && (
        <>
          <ul className="plain-list github-repos">
            {shown.map((r) => (
              <li key={r.id}>{r.fullName}</li>
            ))}
          </ul>
          {repos.data!.length > shown.length && <p className="muted">{t("githubConnect.repositoriesMore", { count: repos.data!.length - shown.length })}</p>}
          <p className="muted">{t("githubConnect.repositoriesHint")}</p>
        </>
      )}
      <div className="form-actions">
        {install && (
          <ExternalLink className={buttonClass()} href={install}>
            {t("githubConnect.manageRepositories")}
          </ExternalLink>
        )}
        {todo && again}
      </div>
    </>
  );
  if (fold && !todo) {
    return (
      <Disclosure title={t("githubConnect.installedTitle")} meta={list.map((i) => i.account).join(", ")}>
        {body}
      </Disclosure>
    );
  }
  return (
    <Card flat title={t("githubConnect.installedTitle")} headingLevel={3}>
      {body}
    </Card>
  );
}
