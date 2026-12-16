import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { PasswordField } from "../../ui/Field";
import { AccountName } from "./accountPassword";
import {
  confirmWithPassword,
  fetchStepUp,
  fetchStepUpMethods,
  finishPasskeyStepUp,
  startPasskeyStepUp,
  startTelegramStepUp,
  type StepUpMethod,
} from "./stepUp";
import { useInMiniApp } from "../telegram/TelegramContext";
import { getAssertion, webauthnSupported } from "./webauthn";

interface Props {
  /** Action scope the grant is for, e.g. "terminal:<runner id>" (from the 403 step_up_required answer). */
  scope: string;
  /** What is being confirmed, in the user's language, e.g. "Open a terminal on runner build-01". */
  action: string;
  /** Methods from the 403 answer; fetched when omitted. */
  methods?: StepUpMethod[];
  /** "sensitive": the grant covers related actions for 5 minutes (KIN-440), and the text says so. */
  tier?: string;
  onGranted: () => void;
  onCancel: () => void;
  /** Poll interval of a Telegram confirmation (tests shorten it). */
  pollMs?: number;
}

type TelegramState =
  | { phase: "idle" | "granted" | "denied" | "expired" }
  | { phase: "waiting"; id: string; expiresAt: number };

/**
 * Step-up confirmation for a dangerous action (KIN-137): a passkey (KIN-152, offered first where the browser has
 * WebAuthn), the password typed again, or a button in the linked Telegram chat (the dialog waits up to 2 minutes).
 * Inside the Telegram Mini App (KIN-456) the passkey is never offered, whatever the server lists: Telegram comes first,
 * then the password. Escape and Cancel close it; the rest of the page is inert while it is open; focus returns to the
 * opener.
 */
export function StepUpDialog({ scope, action, methods: given, tier, onGranted, onCancel, pollMs = 2000 }: Props) {
  const { t, i18n } = useTranslation();
  const id = useId();
  const [methods, setMethods] = useState<StepUpMethod[] | null>(given ?? null);
  const [password, setPassword] = useState("");
  const [passwordError, setPasswordError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [tg, setTg] = useState<TelegramState>({ phase: "idle" });
  const [passkeyWaiting, setPasskeyWaiting] = useState(false);
  const miniApp = useInMiniApp();
  const [webauthn] = useState(webauthnSupported);
  // KIN-456: the Telegram webviews have WebAuthn, but refuse every ceremony for our RP ID (spike KIN-444).
  const canPasskey = webauthn && !miniApp;
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    if (given) return;
    const ctl = new AbortController();
    fetchStepUpMethods(ctl.signal)
      .then((r) => setMethods(r.methods))
      .catch(() => {
        if (!ctl.signal.aborted) setError(t("stepUp.errorGeneric"));
      });
    return () => ctl.abort();
  }, [given, t]);

  // Cancelled while a password or passkey is on its way: the answer must not run the action any more.
  const open = useRef(true);
  useEffect(() => {
    open.current = true;
    return () => {
      open.current = false;
    };
  }, []);

  // The latest onGranted, read when the grant arrives: an owner that re-renders with a new callback (the shell's prompt,
  // KIN-442) must not restart the Telegram poll each time.
  const grantedRef = useRef(onGranted);
  useEffect(() => {
    grantedRef.current = onGranted;
  });

  // Waiting for the Telegram answer: poll the challenge until it is decided or expires.
  const waitingId = tg.phase === "waiting" ? tg.id : null;
  useEffect(() => {
    if (!waitingId) return;
    const ctl = new AbortController();
    const timer = setInterval(() => {
      setNow(Date.now());
      fetchStepUp(waitingId, ctl.signal)
        .then((v) => {
          if (ctl.signal.aborted) return;
          if (v.status === "granted") {
            ctl.abort(); // stop polling: the grant is single use, report it once
            setTg({ phase: "granted" });
            grantedRef.current();
          } else if (v.status === "denied" || v.status === "expired") setTg({ phase: v.status });
        })
        .catch((e: unknown) => {
          if (ctl.signal.aborted) return;
          if (isApiError(e, "not_found")) setTg({ phase: "expired" });
        });
    }, pollMs);
    return () => {
      clearInterval(timer);
      ctl.abort();
    };
  }, [waitingId, pollMs]);

  async function submitPassword(e: FormEvent) {
    e.preventDefault();
    if (!password) {
      setPasswordError(t("stepUp.passwordRequired"));
      return;
    }
    setBusy(true);
    setError(undefined);
    setPasswordError(undefined);
    try {
      await confirmWithPassword(scope, password);
      if (open.current) grantedRef.current();
    } catch (err) {
      if (isApiError(err, "invalid_password")) setPasswordError(t("stepUp.passwordWrong"));
      else if (isApiError(err, "rate_limited")) setError(t("stepUp.rateLimited"));
      else setError(t("stepUp.errorGeneric"));
    } finally {
      setBusy(false);
    }
  }

  async function confirmWithPasskey() {
    setBusy(true);
    setError(undefined);
    setPasskeyWaiting(true);
    try {
      const begin = await startPasskeyStepUp(scope);
      if (!begin.id) throw new Error("passkey step-up without a challenge id");
      const credential = await getAssertion(begin.options);
      const done = await finishPasskeyStepUp(scope, begin.id, credential);
      if (done.status !== "granted") throw new Error(`passkey step-up answered ${done.status}`);
      if (open.current) grantedRef.current();
    } catch (err) {
      if (err instanceof DOMException && (err.name === "NotAllowedError" || err.name === "AbortError")) setError(t("stepUp.passkeyCancelled"));
      else if (isApiError(err, "passkey_invalid")) setError(t("stepUp.passkeyInvalid"));
      else if (isApiError(err, "step_up_required")) setError(t("stepUp.passkeyExpired"));
      else if (isApiError(err, "passkeys_unavailable") || isApiError(err, "method_unavailable")) setError(t("stepUp.passkeyUnavailable"));
      else if (isApiError(err, "rate_limited")) setError(t("stepUp.rateLimited"));
      else setError(t("stepUp.errorGeneric"));
    } finally {
      setPasskeyWaiting(false);
      setBusy(false);
    }
  }

  async function startTelegram() {
    setBusy(true);
    setError(undefined);
    try {
      const v = await startTelegramStepUp(scope, i18n.language.startsWith("ru") ? "ru" : "en");
      setNow(Date.now());
      setTg({ phase: "waiting", id: v.id ?? "", expiresAt: Date.parse(v.expiresAt) });
    } catch (err) {
      if (isApiError(err, "rate_limited")) setError(t("stepUp.rateLimited"));
      else if (isApiError(err, "method_unavailable")) setError(t("stepUp.telegramUnavailable"));
      else setError(t("stepUp.errorGeneric"));
    } finally {
      setBusy(false);
    }
  }

  // A passkey needs WebAuthn in this browser too, outside the Mini App; without it the other ways remain.
  const hasPasskey = canPasskey && (methods?.includes("passkey") ?? false);
  const hasPassword = methods?.includes("password") ?? false;
  const hasTelegram = methods?.includes("telegram") ?? false;
  const usable = hasPasskey || hasPassword || hasTelegram;
  // In the Mini App the Telegram confirmation is the way that always works there, so it leads (Honey primary).
  const telegramFirst = miniApp && hasTelegram;
  // Only a passkey is set up, and the Mini App cannot use it: say where it works instead of "nothing is set up".
  const passkeyElsewhere = miniApp && !usable && webauthn && (methods?.includes("passkey") ?? false);
  const left = tg.phase === "waiting" ? Math.max(0, Math.ceil((tg.expiresAt - now) / 1000)) : 0;
  const leftText = `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`;
  const telegramSection = hasTelegram && (
    <section aria-label={t("stepUp.telegramSection")}>
      {!telegramFirst && (hasPassword || hasPasskey) && <p>{t("stepUp.or")}</p>}
      {tg.phase === "waiting" ? (
        <output className="step-up-waiting">{t("stepUp.telegramWaiting", { left: leftText })}</output>
      ) : (
        <>
          {tg.phase === "denied" && <p role="alert">{t("stepUp.telegramDenied")}</p>}
          {tg.phase === "expired" && <p role="alert">{t("stepUp.telegramExpired")}</p>}
          <Button variant={telegramFirst ? "primary" : "secondary"} disabled={busy} onClick={() => void startTelegram()}>
            {tg.phase === "idle" ? t("stepUp.confirmTelegram") : t("stepUp.retryTelegram")}
          </Button>
        </>
      )}
    </section>
  );

  return (
    <Dialog
      title={t("stepUp.title")}
      role="alertdialog"
      describedBy={id}
      initialFocus="control"
      still
      onClose={onCancel}
      footer={
        <Button onClick={onCancel}>
          {t("stepUp.cancel")}
        </Button>
      }
    >
      <p id={id}>{t(tier === "sensitive" ? "stepUp.introSensitive" : "stepUp.intro", { action })}</p>
      {error && <p role="alert">{error}</p>}
      {methods !== null && !usable && <p role="alert">{t(passkeyElsewhere ? "stepUp.noMethodMiniApp" : "stepUp.noMethod")}</p>}
      {telegramFirst && telegramSection}
      {hasPasskey && (
        <section aria-label={t("stepUp.passkeySection")}>
          <Button variant="primary" disabled={busy} onClick={() => void confirmWithPasskey()}>
            {t("stepUp.confirmPasskey")}
          </Button>
          <p className="muted">{passkeyWaiting ? <output>{t("stepUp.passkeyWaiting")}</output> : t("stepUp.passkeyHint")}</p>
        </section>
      )}
      {hasPassword && (
        <form onSubmit={submitPassword} noValidate>
          <AccountName />
          {(hasPasskey || telegramFirst) && <p>{t("stepUp.orPassword")}</p>}
          <PasswordField
            id="step-up-password"
            name="password"
            label={t("stepUp.password")}
            autoComplete="current-password"
            value={password}
            error={passwordError}
            onChange={(e) => setPassword(e.target.value)}
          />
          <Button type="submit" variant={hasPasskey || telegramFirst ? "secondary" : "primary"} disabled={busy}>
            {t("stepUp.confirmPassword")}
          </Button>
        </form>
      )}
      {!telegramFirst && telegramSection}
    </Dialog>
  );
}
