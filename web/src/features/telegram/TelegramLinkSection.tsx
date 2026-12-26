import { useEffect, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { CopyButton } from "../../ui/CopyButton";
import { ExternalLink } from "../../ui/ExternalLink";
import { TextField } from "../../ui/Field";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { closeWhenRefused } from "../../ui/refusal";
import { formatDateTime } from "../../ui/format";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useMe } from "../identity/api";
import { useAuthMethods, useCancelLink, useCompleteLink, useStartLink, useTelegramLink, useUnlink } from "./api";
import { TelegramLoginButton } from "./TelegramLoginButton";

const fields = ["code"] as const;

/** Account page: link this account to Telegram (two-sided confirmation) or unlink it. */
export function TelegramLinkSection({ onCodeTyped }: { onCodeTyped?: (typed: boolean) => void } = {}) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const status = useTelegramLink();
  const start = useStartLink();
  const cancel = useCancelLink();
  const complete = useCompleteLink();
  const unlink = useUnlink();
  const methods = useAuthMethods();
  const isOwner = useMe(false).data?.role === "owner";
  const telegramUrl = methods.data?.telegram?.authUrl;
  const [url, setUrl] = useState<string>();
  const [code, setCode] = useState("");
  const [formError, setFormError] = useState<string>();
  const [confirmUnlink, setConfirmUnlink] = useState(false);
  const { errors, show, clear, register } = useFieldErrors(fields);
  const data = useShownData(status);
  closeWhenRefused(status, confirmUnlink, () => setConfirmUnlink(false));
  // KIN-681: the page keeps one main button, and a code being typed takes it.
  const codeTyped = code !== "" && !data?.identity && data?.request?.state === "awaiting_code";
  useEffect(() => {
    onCodeTyped?.(codeTyped);
    return () => onCodeTyped?.(false);
  }, [codeTyped, onCodeTyped]);

  async function onStart() {
    setFormError(undefined);
    try {
      const r = await start.mutateAsync();
      setUrl(r.url);
    } catch (err) {
      setFormError(errorMessage(t, err));
    }
  }

  /** KIN-635: a refusal to cancel is said, as for the other actions of the section. */
  function onCancel(done?: () => void) {
    setFormError(undefined);
    cancel.mutate(undefined, { onSuccess: done, onError: (err) => setFormError(errorMessage(t, err)) });
  }

  async function onComplete(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    const c = code.replace(/\s+/g, "");
    if (!/^\d{6}$/.test(c)) {
      show({ code: t("telegram.codeFormat") });
      return;
    }
    try {
      await complete.mutateAsync(c);
      setCode("");
      setUrl(undefined);
      notify(t("telegram.linked"));
    } catch (err) {
      if (isApiError(err, "link_code_wrong")) show({ code: t("telegram.codeWrong") });
      else setFormError(errorMessage(t, err));
    }
  }

  const heading = (
    <h2 id="tg-section" tabIndex={-1}>
      {t("telegram.sectionTitle")}
    </h2>
  );
  if (status.isPending)
    return (
      <section className="card flat" aria-labelledby="tg-section">
        {heading}
        <Loading />
      </section>
    );
  if (!data)
    return (
      <section className="card flat" aria-labelledby="tg-section">
        {heading}
        <ErrorState message={errorMessage(t, status.error)} onRetry={() => void status.refetch()} />
      </section>
    );
  const { configured, identity, request } = data;
  const state = request?.state;

  return (
    <section className="card flat" aria-labelledby="tg-section">
      {heading}
      <FormAlert message={formError} />
      {identity ? (
        <>
          <p>
            {t("telegram.linkedAs", {
              name: identity.username ? `@${identity.username}` : identity.telegramId,
              date: formatDateTime(identity.linkedAt, i18n.language),
            })}
          </p>
          <div className="form-actions">
            <Button variant="danger" onClick={() => setConfirmUnlink(true)}>
              {t("telegram.unlink")}
            </Button>
          </div>
          {confirmUnlink && (
            <ConfirmDialog
              title={t("telegram.unlinkConfirmTitle")}
              text={t("telegram.unlinkConfirmText")}
              confirmLabel={t("telegram.unlink")}
              cancelLabel={t("telegram.keepLinked")}
              busy={unlink.isPending}
              onCancel={() => setConfirmUnlink(false)}
              onConfirm={() =>
                unlink.mutate(undefined, {
                  onSuccess: () => notify(t("telegram.unlinked")),
                  onError: (err) => setFormError(errorMessage(t, err)),
                  onSettled: () => setConfirmUnlink(false),
                })
              }
            />
          )}
        </>
      ) : !configured ? (
        // KIN-188: the Owner is the one who sets Telegram up, so the Owner gets the way there, not "ask the Owner".
        isOwner ? (
          <p className="muted">
            {t("telegram.notConfiguredOwner")} <Link to="/settings/telegram">{t("telegram.setUpLink")}</Link>
          </p>
        ) : (
          <p className="muted">{t("telegram.notConfigured")}</p>
        )
      ) : state === "awaiting_code" ? (
        <>
          <p>{t("telegram.confirmedBy", { name: request?.telegramName ?? "" })}</p>
          <form noValidate onSubmit={onComplete} aria-label={t("telegram.codeFormTitle")}>
            <TextField
              ref={register("code")}
              label={t("telegram.code")}
              hint={t("telegram.codeHint")}
              error={errors.code}
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={7}
              value={code}
              onChange={(e) => {
                setCode(e.target.value);
                clear("code");
              }}
            />
            <div className="form-actions">
              <Button type="submit" variant={code ? "primary" : "secondary"} loading={complete.isPending} loadingText={t("form.submitting")}>
                {t("telegram.finishLink")}
              </Button>
              <Button disabled={cancel.isPending} onClick={() => onCancel()}>
                {t("telegram.notMe")}
              </Button>
            </div>
          </form>
        </>
      ) : state === "awaiting_telegram" && url ? (
        <>
          <p>{t("telegram.openLink", { date: formatDateTime(request!.expiresAt, i18n.language) })}</p>
          <p className="secret-value link">
            <ExternalLink href={url}>{url}</ExternalLink>
          </p>
          <div className="form-actions">
            <CopyButton text={url} failedHint={t("telegram.copyFailed")} />
            <Button disabled={cancel.isPending} onClick={() => onCancel(() => setUrl(undefined))}>
              {t("telegram.cancelLink")}
            </Button>
          </div>
          <Loading label={t("telegram.waiting")} />
        </>
      ) : (
        <>
          <p>{state === "expired" || state === "cancelled" ? t(`telegram.request_${state}`) : t("telegram.intro")}</p>
          <div className="form-actions">
            <Button loading={start.isPending} loadingText={t("form.submitting")} onClick={() => void onStart()}>
              {t("telegram.startLink")}
            </Button>
          </div>
          {telegramUrl && (
            <>
              <p className="or-divider">{t("telegramWeb.or")}</p>
              <p className="muted">{t("telegramWeb.linkHint")}</p>
              <TelegramLoginButton authUrl={telegramUrl} intent="link" label={t("telegramWeb.linkWithLogin")} />
            </>
          )}
        </>
      )}
    </section>
  );
}
