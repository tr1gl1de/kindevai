import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { TelegramCheckReason, TelegramConnection, TelegramConnectionCheck, TelegramUpdateMode } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { Checkbox, Radio, RadioGroup } from "../../ui/Choice";
import { TextField } from "../../ui/Field";
import { FormFooter } from "../../ui/FormFooter";
import { SecretField } from "../../ui/SecretField";
import { errorMessage, useShownData } from "../../ui/errors";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { useFieldErrors } from "../../ui/form";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useRequestConnectionCheck, useSaveTelegramConnection, useTelegramConnection, useTelegramConnectionCheck } from "./api";
import { proxyAddressError, proxyErrorCode, type ProxyErrorCode } from "./proxyAddress";

const fields = ["proxyUrl", "proxyUsername", "proxyPassword"] as const;
type Field = (typeof fields)[number];

const reasons = ["proxy_unreachable", "proxy_auth_failed", "timeout", "conflict", "bot_token_rejected", "not_configured", "network", "expired", "unknown"] as const;
type KnownReason = (typeof reasons)[number];
/** A reason this build has no text for reads as "unknown", never as a raw code. */
const knownReason = (r: TelegramCheckReason | undefined): KnownReason => reasons.find((k) => k === r) ?? "unknown";

/**
 * Owner: how the bot reaches Telegram (when it asks for updates, through which proxy) and the "Check connection"
 * button. A save applies to the running bot at once. The proxy login and password are write-only.
 */
export function ConnectionSection() {
  const { t } = useTranslation();
  const connection = useTelegramConnection();
  const c = useShownData(connection);
  return (
    <Section title={t("telegram.connectionTitle")} description={t("telegram.connectionIntro")}>
      {connection.isError && !c ? (
        <ErrorState message={errorMessage(t, connection.error)} onRetry={() => void connection.refetch()} />
      ) : !c ? (
        <Loading />
      ) : (
        <ConnectionForm loaded={c} />
      )}
    </Section>
  );
}

function ConnectionForm({ loaded }: { loaded: TelegramConnection }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveTelegramConnection();
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [mode, setMode] = useState<TelegramUpdateMode>(loaded.updateMode);
  const [values, setValues] = useState({ proxyUrl: loaded.proxyUrl, proxyUsername: "", proxyPassword: "" });
  const [forget, setForget] = useState(false);
  const [formError, setFormError] = useState<string>();

  const url = values.proxyUrl.trim();
  const typed = values.proxyUsername.trim() !== "" || values.proxyPassword !== "";
  // What is stored can be removed only while the proxy stays and nothing new is typed over it.
  const canForget = loaded.proxyCredentialsSet && url !== "" && !typed;
  const dirty = mode !== loaded.updateMode || url !== loaded.proxyUrl || typed || (canForget && forget);
  const message = (code: ProxyErrorCode) => t(`telegram.proxyErr_${code}`);

  function validate() {
    const e: Partial<Record<Field, string>> = {};
    const address = proxyAddressError(url, typed);
    if (address) e.proxyUrl = message(address);
    if (typed && values.proxyUsername.trim() === "") e.proxyUsername = message("proxy_username_required");
    else if (values.proxyUsername.includes(":")) e.proxyUsername = message("proxy_username_format");
    return e;
  }

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    const e = validate();
    if (Object.keys(e).length) {
      show(e);
      return;
    }
    try {
      const saved = await save.mutateAsync({
        updateMode: mode,
        proxyUrl: url,
        proxyUsername: values.proxyUsername.trim(),
        proxyPassword: values.proxyPassword,
        clearProxyCredentials: canForget && forget,
      });
      save.reset(); // drop the variables holding the proxy password
      setMode(saved.updateMode);
      setValues({ proxyUrl: saved.proxyUrl, proxyUsername: "", proxyPassword: "" });
      setForget(false);
      notify(t("telegram.connectionSaved"));
    } catch (err) {
      const code = isApiError(err, "validation") ? proxyErrorCode(err.detail) : undefined;
      if (code && isApiError(err) && fields.includes(err.field as Field)) show({ [err.field as Field]: message(code) });
      else setFormError(errorMessage(t, err));
    }
  }

  const set = (f: Field) => (e: { target: { value: string } }) => {
    setValues((v) => ({ ...v, [f]: e.target.value }));
    clear(f);
    if (f !== "proxyPassword") clear("proxyUrl"); // "enter the address first" goes with the login it was about
  };

  return (
    <>
      <FormAlert message={formError} />
      <form noValidate onSubmit={onSubmit} aria-label={t("telegram.connectionTitle")}>
        <RadioGroup legend={t("telegram.updateMode")} layout="spaced" value={mode} onValueChange={setMode}>
          <Radio value="on_demand" note={t("telegram.updateModeNote_on_demand")}>
            {t("telegram.updateMode_on_demand")}
          </Radio>
          <Radio value="always" note={t("telegram.updateModeNote_always")}>
            {t("telegram.updateMode_always")}
          </Radio>
        </RadioGroup>
        <TextField
          ref={register("proxyUrl")}
          label={t("telegram.proxyUrl")}
          hint={t("telegram.proxyUrlHint")}
          keepHint
          error={errors.proxyUrl}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          inputMode="url"
          value={values.proxyUrl}
          onChange={set("proxyUrl")}
        />
        <TextField
          ref={register("proxyUsername")}
          label={t("telegram.proxyUsername")}
          hint={loaded.proxyCredentialsSet ? t("telegram.proxyCredentialsKept") : t("telegram.proxyUsernameHint")}
          keepHint
          error={errors.proxyUsername}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          value={values.proxyUsername}
          onChange={set("proxyUsername")}
        />
        <SecretField
          ref={register("proxyPassword")}
          label={t("telegram.proxyPassword")}
          hint={t("telegram.proxyPasswordHint")}
          keepHint
          error={errors.proxyPassword}
          value={values.proxyPassword}
          onChange={set("proxyPassword")}
        />
        {canForget && (
          <Checkbox checked={forget} onCheckedChange={setForget}>
            {t("telegram.proxyCredentialsForget")}
          </Checkbox>
        )}
        <FormFooter dirty={dirty} saving={save.isPending} label={t("telegram.saveConnection")} />
      </form>
      <CheckConnection unsaved={dirty} savedAt={loaded.updatedAt} />
    </>
  );
}

/** The button queues a check on the server; the line under it is the last check, read again while it runs. */
function CheckConnection({ unsaved, savedAt }: { unsaved: boolean; savedAt: string | null }) {
  const { t } = useTranslation();
  const last = useTelegramConnectionCheck();
  const request = useRequestConnectionCheck();
  const check = last.data?.check ?? null;
  const running = request.isPending || check?.state === "pending";
  const failed = request.error ?? (last.data ? null : last.error);
  return (
    <div className="tg-check">
      <div className="tg-check-action">
        <Button onClick={() => request.mutate()} disabled={unsaved} loading={running} loadingText={t("telegram.checkRunning")}>
          {t("telegram.checkConnection")}
        </Button>
        {unsaved && <span className="muted">{t("telegram.checkUnsaved")}</span>}
      </div>
      {failed ? (
        <p role="alert" className="form-alert">
          {errorMessage(t, failed)}
        </p>
      ) : (
        <CheckResult check={check} savedAt={savedAt} />
      )}
    </div>
  );
}

function CheckResult({ check, savedAt }: { check: TelegramConnectionCheck | null; savedAt: string | null }) {
  const { t, i18n } = useTranslation();
  let text: string;
  if (!check) text = t("telegram.checkNone");
  else if (check.state === "pending") text = t("telegram.checkPending");
  else if (check.state === "ok") text = check.botUsername ? t("telegram.checkOk", { bot: check.botUsername }) : t("telegram.checkOkUnnamed");
  else text = t(`telegram.checkReason_${knownReason(check.reason)}`);
  const done = check && check.state !== "pending" ? check : null;
  // A result says nothing about settings saved after it was asked for.
  const outdated = done && savedAt !== null && Date.parse(savedAt) > Date.parse(done.requestedAt);
  return (
    <p className={check?.state === "failed" ? "tg-check-result" : "tg-check-result muted"} aria-live="polite" aria-busy={check?.state === "pending"}>
      {done && <strong>{t(done.state === "ok" ? "telegram.checkLabel_ok" : "telegram.checkLabel_failed")} </strong>}
      {text}
      {done?.finishedAt && <span className="muted"> {t("telegram.checkedAt", { date: formatDateTime(done.finishedAt, i18n.language) })}</span>}
      {outdated && <span className="muted"> {t("telegram.checkOutdated")}</span>}
    </p>
  );
}
