import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { Badge } from "../../ui/Badge";
import { CopyButton } from "../../ui/CopyButton";
import { TextField } from "../../ui/Field";
import { SecretField } from "../../ui/SecretField";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useFieldErrors } from "../../ui/form";
import { FormFooter } from "../../ui/FormFooter";
import { useNotify } from "../../ui/notify";
import { PageHeader } from "../../ui/PageHeader";
import { useFirstLoad } from "../../ui/useFirstLoad";
import type { TelegramSettings } from "../../api/types";
import { useSetupGuide } from "../setup/guide";
import { useSaveTelegramSettings, useTelegramSettings } from "./api";
import { ConnectionSection } from "./ConnectionSection";
import { miniAppAddress } from "./miniAppAddress";
import { Disclosure } from "../../ui/Disclosure";
import "./telegram.css";

const fields = ["botUsername", "appShortName", "botToken"] as const;
type Field = (typeof fields)[number];

/**
 * Owner: the bot and the Mini App (KIN-279: whether they are set, where each value comes from), then how the bot reaches
 * Telegram (update mode, proxy, connection check). The token is write-only.
 */
export function TelegramSettingsPage() {
  const { t } = useTranslation();
  const settings = useTelegramSettings();
  const guide = useSetupGuide();
  const loading = useFirstLoad(settings, guide);
  const s = useShownData(settings);
  const failed = settings.isError && !s;
  return (
    <div className="narrow-form">
      <PageHeader
        title={t("telegram.settingsTitle")}
        status={s && !loading && <Badge tone={s.configured ? "neutral" : "warning"}>{t(`overview.integration_${s.configured ? "configured" : "missing"}`)}</Badge>}
      />
      <p className="muted">{t("telegram.settingsIntro")}</p>
      {failed ? (
        <ErrorState message={errorMessage(t, settings.error)} onRetry={() => void settings.refetch()} />
      ) : !s || loading ? (
        <Loading />
      ) : (
        <>
          <Steps configured={s.configured} publicUrl={guide.data?.publicUrl} />
          <SettingsForm loaded={s} />
          <ConnectionSection />
        </>
      )}
    </div>
  );
}

/** Where BotFather gives each value, with the address it asks for; folded once the bot is set. */
function Steps({ configured, publicUrl }: { configured: boolean; publicUrl?: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(!configured);
  const [byPerson, setByPerson] = useState(false);
  const [was, setWas] = useState(configured);
  if (was !== configured) {
    setWas(configured);
    if (configured && !byPerson) setOpen(false);
  }
  const address = publicUrl === undefined ? null : miniAppAddress(publicUrl);
  return (
    <>
      {publicUrl !== undefined && !address && (
        <p className="warning" role="note">
          {t("setupGuide.telegramHttps")}
        </p>
      )}
      <Disclosure title={t("telegram.stepsTitle")} open={open}
        onOpenChange={(now) => {
          setOpen(now);
          setByPerson(now);
        }}>
        <ol className="steps">
          <li>{t("telegram.stepBot")}</li>
          <li>
            {t("telegram.stepApp")}
            {address && (
              <>
                {" "}
                {t("telegram.stepAddress")}
                <div className="mini-app-address">
                  <code>{address}</code>
                  <CopyButton text={address} label={t("setupGuide.copyMiniAppUrl")} failedHint={t("runners.copyFailed")} />
                </div>
              </>
            )}
          </li>
          <li>{t("telegram.stepShort")}</li>
        </ol>
      </Disclosure>
    </>
  );
}

export function SettingsForm({ loaded }: { loaded: TelegramSettings }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const save = useSaveTelegramSettings();
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [values, setValues] = useState({
    botUsername: loaded.botUsername,
    appShortName: loaded.appShortName,
    botToken: "",
  });
  const [formError, setFormError] = useState<string>();

  function validate() {
    const e: Partial<Record<Field, string>> = {};
    if (!/^@?[A-Za-z][A-Za-z0-9_]{1,28}bot$/i.test(values.botUsername.trim()))
      e.botUsername = t("validation.bot_username_format");
    if (!/^[A-Za-z0-9][A-Za-z0-9_]{2,63}$/.test(values.appShortName.trim()))
      e.appShortName = t("validation.app_short_name_format");
    const tok = values.botToken.trim();
    if (tok === "" && !loaded.tokenSet)
      e.botToken = t("validation.bot_token_required");
    else if (tok !== "" && !/^\d{5,20}:[A-Za-z0-9_-]{30,64}$/.test(tok))
      e.botToken = t("validation.bot_token_format");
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
        botUsername: values.botUsername.trim(),
        appShortName: values.appShortName.trim(),
        botToken: values.botToken.trim(),
      });
      save.reset(); // drop the variables holding the token
      setValues({ botUsername: saved.botUsername, appShortName: saved.appShortName, botToken: "" });
      notify(t("telegram.settingsSaved"));
    } catch (err) {
      if (isApiError(err, "validation") && fields.includes(err.field as Field))
        show({
          [err.field as Field]: t(
            `validation.${err.detail}` as "validation.bot_token_format",
          ),
        });
      else setFormError(errorMessage(t, err));
    }
  }

  const dirty = values.botToken !== "" || values.botUsername !== loaded.botUsername || values.appShortName !== loaded.appShortName;
  const set = (f: Field) => (e: { target: { value: string } }) => {
    setValues((v) => ({ ...v, [f]: e.target.value }));
    clear(f);
  };

  return (
    <>
      <p className={loaded.configured ? undefined : "muted"}>
        {loaded.configured && loaded.updatedAt
          ? t("telegram.settingsConfigured", {
              date: formatDateTime(loaded.updatedAt, i18n.language),
            })
          : t("telegram.settingsNotConfigured")}
      </p>
      <FormAlert message={formError} />
      <form
        noValidate
        onSubmit={onSubmit}
        aria-label={t("telegram.settingsTitle")}
      >
        <TextField
          ref={register("botUsername")}
          label={t("telegram.botUsername")}
          hint={t("telegram.botUsernameHint")}
          error={errors.botUsername}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          value={values.botUsername}
          onChange={set("botUsername")}
        />
        <TextField
          ref={register("appShortName")}
          label={t("telegram.appShortName")}
          hint={t("telegram.appShortNameHint")}
          error={errors.appShortName}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          value={values.appShortName}
          onChange={set("appShortName")}
        />
        <SecretField
          ref={register("botToken")}
          label={t("telegram.botToken")}
          hint={
            loaded.tokenSet
              ? t("telegram.botTokenKeep")
              : t("telegram.botTokenHint")
          }
          keepHint
          error={errors.botToken}
          value={values.botToken}
          onChange={set("botToken")}
        />
        <FormFooter
          dirty={dirty}
          saving={save.isPending}
          label={t("telegram.saveSettings")}
          sticky={dirty}
          main
        />
      </form>
    </>
  );
}
