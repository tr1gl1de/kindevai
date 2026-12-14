import { useState, type ChangeEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { ConnectionCheck } from "../../api/types";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { CopyButton } from "../../ui/CopyButton";
import { DataTable, type Column } from "../../ui/DataTable";
import { TextField } from "../../ui/Field";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { FormDialog } from "../../ui/FormDialog";
import { formatDateTime } from "../../ui/format";
import { useListMotion } from "../../ui/motion/useListMotion";
import { useNotify } from "../../ui/notify";
import { fieldError } from "./fieldError";
import { generateSecret } from "./secret";
import {
  useDisableWebhook,
  useIntakeSettings,
  useLinkYouTrackUser,
  useSavePollInterval,
  useSaveWebhookSecret,
  useUnlinkYouTrackUser,
  type IntakeSettings,
  type IntakeState,
  type YouTrackUserLink,
} from "./intakeApi";

/**
 * Owner-only: how YouTrack issues come in (KIN-279: what is set, each form on demand) — polling, the optional webhook and
 * the YouTrack ↔ account links. `check`: the connection's last test, without which nothing can come in.
 */
export function IntakeSettingsSection({ check }: { check: ConnectionCheck["status"] }) {
  const { t, i18n } = useTranslation();
  const settings = useIntakeSettings();
  const [open, setOpen] = useState<"poll" | "webhook">();
  const close = () => setOpen(undefined);
  const s = settings.data;
  return (
    <section aria-labelledby="intake-title">
      <h3 id="intake-title">{t("intake.title")}</h3>
      <p className="muted">{t("intake.intro")}</p>
      {settings.isPending && <Loading />}
      {settings.isError && <ErrorState message={errorMessage(t, settings.error)} onRetry={() => void settings.refetch()} />}
      {s && (
        <>
          <div className="system-rows">
            <div className="system-row">
              <Health health={s.health} check={check} />
            </div>
            <div className="system-row">
              <div>
                <p>
                  <strong>{t("intake.pollTitle")}</strong>
                </p>
                <p className="muted small">{t("intake.pollEvery", { count: s.pollIntervalSeconds })}</p>
              </div>
              <Button size="sm" aria-label={t("intake.changePoll")} onClick={() => setOpen("poll")}>
                {t("intake.change")}
              </Button>
            </div>
            <div className="system-row">
              <div>
                <p>
                  <strong>{t("intake.webhookTitle")}</strong>
                </p>
                <p className="muted small">
                  {s.webhookSecret.set
                    ? t("intake.webhookSecretSet", { date: s.webhookSecret.updatedAt ? formatDateTime(s.webhookSecret.updatedAt, i18n.language) : "" })
                    : t("intake.webhookOff")}
                </p>
              </div>
              <Button size="sm" aria-label={t("intake.setUpWebhook")} onClick={() => setOpen("webhook")}>
                {t("integrations.setUp")}
              </Button>
            </div>
          </div>
          <UserLinks links={s.links} />
          {open === "poll" && <PollInterval current={s.pollIntervalSeconds} onDone={close} />}
          {open === "webhook" && <Webhook settings={s} onDone={close} />}
        </>
      )}
    </section>
  );
}

export function StateText({ state }: { state: IntakeState }) {
  const { t } = useTranslation();
  const known: IntakeState[] = ["ok", "degraded", "circuit_open"];
  return <strong>{t(`intake.state_${known.includes(state) ? state : "degraded"}`)}</strong>;
}

/** Polling that has not failed yet says "ok": without a connection that passed its test it must not read as "working". */
function Health({ health, check }: { health: IntakeSettings["health"]; check: ConnectionCheck["status"] }) {
  const { t } = useTranslation();
  if (check !== "ok" && health.state === "ok") {
    return (
      <p aria-live="polite">
        {t("intake.statusTitle")}: <strong>{t(check === "failed" ? "intake.state_notConnected" : "intake.state_untested")}</strong>
      </p>
    );
  }
  return (
    <p aria-live="polite">
      {t("intake.statusTitle")}: <StateText state={health.state} />
      {health.lastError && health.state !== "ok" && <span className="muted"> {t("intake.lastError", { error: health.lastError })}</span>}
    </p>
  );
}

function PollInterval({ current, onDone }: { current: number; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSavePollInterval();
  const { errors, show, clear, register } = useFieldErrors(["pollIntervalSeconds"] as const);
  const [value, setValue] = useState(String(current));
  const [formError, setFormError] = useState<string>();

  async function submit() {
    setFormError(undefined);
    const n = Number(value);
    if (!Number.isInteger(n) || n < 15 || n > 3600) {
      show({ pollIntervalSeconds: t("validation.poll_interval_range") });
      return;
    }
    try {
      await save.mutateAsync(n);
      notify(t("intake.pollSaved"));
      onDone();
    } catch (err) {
      if (isApiError(err, "validation")) show({ pollIntervalSeconds: fieldError(t, err.detail) });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={t("intake.pollTitle")}
      saveLabel={t("intake.savePoll")}
      size="sm"
      dirty={value !== String(current)}
      saving={save.isPending}
      error={formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <TextField
        ref={register("pollIntervalSeconds")}
        label={t("intake.pollInterval")}
        hint={t("intake.pollIntervalHint")}
        error={errors.pollIntervalSeconds}
        type="number"
        inputMode="numeric"
        min={15}
        max={3600}
        value={value}
        onChange={(e) => {
          setValue(e.target.value);
          clear("pollIntervalSeconds");
        }}
      />
    </FormDialog>
  );
}

function Webhook({ settings, onDone }: { settings: IntakeSettings; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveWebhookSecret();
  const disable = useDisableWebhook();
  const { errors, show, clear, register } = useFieldErrors(["webhookSecret"] as const);
  const [secret, setSecret] = useState("");
  const [generated, setGenerated] = useState(false);
  const [formError, setFormError] = useState<string>();
  const [confirm, setConfirm] = useState(false);

  async function submit() {
    setFormError(undefined);
    if (!secret.trim()) {
      show({ webhookSecret: t("form.required") });
      return;
    }
    try {
      await save.mutateAsync(secret.trim());
      save.reset();
      notify(t("intake.webhookSaved"));
      onDone();
    } catch (err) {
      save.reset();
      if (isApiError(err, "validation")) show({ webhookSecret: fieldError(t, err.detail) });
      else setFormError(errorMessage(t, err));
    }
  }

  async function doDisable() {
    setFormError(undefined);
    try {
      await disable.mutateAsync();
      notify(t("intake.webhookDisabled"));
      onDone();
    } catch (err) {
      setFormError(errorMessage(t, err));
      setConfirm(false);
    }
  }

  const ws = settings.webhookSecret;
  return (
    <FormDialog
      title={t("intake.webhookTitle")}
      saveLabel={t("intake.saveWebhook")}
      dirty={secret !== ""}
      saving={save.isPending}
      error={formError}
      onSubmit={() => void submit()}
      onClose={onDone}
      actions={
        ws.set && (
          <Button variant="ghost" onClick={() => setConfirm(true)}>
            {t("intake.disableWebhook")}
          </Button>
        )
      }
    >
      <p>{t("intake.webhookAbout")}</p>
      <p className="muted small webhook-call">{t("intake.webhookHint", { path: `${window.location.origin}${settings.webhookPath}`, header: settings.webhookHeader })}</p>
      <TextField
        ref={register("webhookSecret")}
        label={t("intake.webhookSecret")}
        hint={generated ? t("intake.generatedSecret") : t("intake.webhookSecretHint")}
        keepHint
        error={errors.webhookSecret}
        type={generated ? "text" : "password"}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        value={secret}
        onChange={(e) => {
          setSecret(e.target.value);
          setGenerated(false);
          clear("webhookSecret");
        }}
      />
      <div className="form-actions">
        <Button
          onClick={() => {
            setSecret(generateSecret());
            setGenerated(true);
            clear("webhookSecret");
          }}
        >
          {t("intake.generateSecret")}
        </Button>
        {generated && secret && <CopyButton text={secret} failedHint={t("intake.generatedSecret")} />}
      </div>
      {confirm && (
        <ConfirmDialog
          title={t("intake.disableWebhook")}
          text={t("intake.disableWebhookText")}
          confirmLabel={t("intake.disableWebhook")}
          cancelLabel={t("users.cancel")}
          busy={disable.isPending}
          onConfirm={() => void doDisable()}
          onCancel={() => setConfirm(false)}
        />
      )}
    </FormDialog>
  );
}

const linkFields = ["login", "youtrackLogin"] as const;

/** Whose issues run for whom: the list, adding one in a dialog. */
function UserLinks({ links }: { links: YouTrackUserLink[] }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const unlink = useUnlinkYouTrackUser();
  const motion = useListMotion();
  const [error, setError] = useState<string>();
  const [confirm, setConfirm] = useState<YouTrackUserLink | null>(null);
  const [adding, setAdding] = useState(false);

  async function doUnlink(l: YouTrackUserLink) {
    setError(undefined);
    const request = unlink.mutateAsync(l.userId);
    motion.expectChange(request);
    try {
      await request;
      notify(t("intake.unlinked", { login: l.login || l.youtrackLogin }));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(null);
    }
  }

  const columns: Column<YouTrackUserLink>[] = [
    { key: "youtrack", header: t("intake.youtrackLogin"), render: (l) => l.youtrackLogin },
    { key: "login", inList: "facts", header: t("intake.account"), render: (l) => l.login },
    {
      key: "actions",
      inList: "actions",
      hideHeader: true,
      className: "cell-actions",
      header: t("members.actions"),
      render: (l) => (
        <Button size="sm" variant="ghost" aria-label={t("intake.unlinkLabel", { login: l.login || l.youtrackLogin })} onClick={() => setConfirm(l)}>
          {t("intake.unlink")}
        </Button>
      ),
    },
  ];

  return (
    <>
      <div className="system-row">
        <div>
          <h4>{t("intake.usersTitle")}</h4>
          <p className="muted small">{t("intake.usersHint")}</p>
        </div>
        <Button size="sm" onClick={() => setAdding(true)}>
          {t("intake.linkUser")}
        </Button>
      </div>
      <FormAlert message={error} />
      <DataTable
        caption={t("intake.usersTitle")}
        columns={columns}
        rows={links}
        rowKey={(l) => l.userId}
        listBelow={420}
        motion={motion}
        empty={<p className="muted">{t("intake.noLinks")}</p>}
      />
      {adding && <LinkUser onDone={() => setAdding(false)} />}
      {confirm && (
        <ConfirmDialog
          title={t("intake.unlinkTitle", { login: confirm.login || confirm.youtrackLogin, youtrackLogin: confirm.youtrackLogin })}
          text={t("intake.unlinkText")}
          confirmLabel={t("intake.unlink")}
          cancelLabel={t("users.cancel")}
          busy={unlink.isPending}
          onConfirm={() => void doUnlink(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
    </>
  );
}

function LinkUser({ onDone }: { onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const link = useLinkYouTrackUser();
  const { errors, show, clear, register, count } = useFieldErrors(linkFields);
  const [values, setValues] = useState({ login: "", youtrackLogin: "" });
  const [formError, setFormError] = useState<string>();

  async function submit() {
    setFormError(undefined);
    const missing: Partial<Record<(typeof linkFields)[number], string>> = {};
    if (!values.login.trim()) missing.login = t("form.required");
    if (!values.youtrackLogin.trim()) missing.youtrackLogin = t("form.required");
    if (Object.keys(missing).length) {
      show(missing);
      return;
    }
    try {
      const l = await link.mutateAsync({ login: values.login.trim(), youtrackLogin: values.youtrackLogin.trim() });
      notify(t("intake.linked", { login: l.login, youtrackLogin: l.youtrackLogin }));
      onDone();
    } catch (err) {
      const f = isApiError(err) ? err.field : undefined;
      if (isApiError(err, "youtrack_login_taken")) show({ youtrackLogin: t("intake.loginTaken") });
      else if (isApiError(err, "validation") && (f === "login" || f === "youtrackLogin")) show({ [f]: fieldError(t, err.detail) });
      else setFormError(errorMessage(t, err));
    }
  }

  const field = (k: (typeof linkFields)[number]) => ({
    ref: register(k),
    error: errors[k],
    autoCapitalize: "none",
    autoComplete: "off",
    spellCheck: false,
    value: values[k],
    onChange: (e: ChangeEvent<HTMLInputElement>) => {
      setValues((v) => ({ ...v, [k]: e.target.value }));
      clear(k);
    },
  });

  return (
    <FormDialog
      title={t("intake.linkUser")}
      saveLabel={t("intake.linkSave")}
      size="sm"
      dirty={values.login !== "" || values.youtrackLogin !== ""}
      saving={link.isPending}
      error={count ? t("form.summary", { count }) : formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <TextField label={t("intake.youtrackLogin")} hint={t("intake.youtrackLoginHint")} {...field("youtrackLogin")} />
      <TextField label={t("intake.account")} hint={t("intake.accountHint")} {...field("login")} />
    </FormDialog>
  );
}
