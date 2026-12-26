import { useCallback, useRef, useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { isApiError } from "../../api/client";
import type { OwnPasskey } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { PasswordField, TextField } from "../../ui/Field";
import { Intro } from "../../ui/Intro";
import { Input } from "../../ui/Input";
import { EmptyState, ErrorState, FormAlert, Loading, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useTelegramLink } from "../telegram/api";
import { TelegramLinkSection } from "../telegram/TelegramLinkSection";
import { useInMiniApp } from "../telegram/TelegramContext";
import { keys as identityKeys, useMe } from "./api";
import { AccountName } from "./accountPassword";
import { ChangePasswordForm } from "./ChangePasswordForm";
import { isPasskeyCancel } from "./passkey";
import { PasskeyIcon } from "./PasskeyIcon";
import { useAddPasskey, usePasskeys, useRemovePassword, useRenamePasskey, useRevokePasskey } from "./securityApi";
import { SessionsSection } from "./SessionsSection";
import { StepUpDialog } from "./StepUpDialog";
import { useShownData } from "../../ui/errors";
import { closeWhenRefused } from "../../ui/refusal";
import { webauthnCreateSupported } from "./webauthnCreate";
import "./security.css";

/** Passkey names: 1–64 characters (KIN-147). */
const MAX_NAME = 64;

type SecurityT = TFunction;

/**
 * Account → Security (KIN-151): every way to sign in, in the order of the sign-in page — passkeys, Telegram, password —
 * then the active sessions (KIN-176).
 * Removing a method the account cannot do without is refused by the server (409 last_sign_in_method, KIN-149), and so
 * is leaving passkeys only with fewer than two (409 passkey_only_needs_two, KIN-443).
 */
export function SecurityPage() {
  const { t } = useTranslation();
  const me = useMe(false).data;
  const passkeys = usePasskeys();
  const telegram = useTelegramLink();
  const pkCount = passkeys.data?.passkeys.length;
  const linked = telegram.data ? !!telegram.data.identity : undefined;
  // KIN-681: one Honey button in view. It is the passkey's until another form is being filled in; a typed Telegram code,
  // a step already under way, outranks a new password.
  const [passwordTyped, setPasswordTyped] = useState(false);
  const [codeTyped, setCodeTyped] = useState(false);
  return (
    <div className="narrow security-page">
      <PageHeading>{t("security.title")}</PageHeading>
      <p className="security-intro">{t("security.intro")}</p>
      <PasskeysSection quiet={passwordTyped || codeTyped} />
      <TelegramLinkSection onCodeTyped={setCodeTyped} />
      <PasswordSection hasPassword={me?.hasPassword !== false} removal={passwordRemoval(pkCount, linked)} passkeys={pkCount} linked={linked} outranked={codeTyped} onTyped={setPasswordTyped} />
      <SessionsSection />
    </div>
  );
}

/**
 * What the password section offers instead of the password (KIN-151, KIN-443): "remove" while Telegram is linked (or
 * either list is loading or failed: the server's 409 stays the real guard), "passkeyOnly" with two or more passkeys
 * and no Telegram, "needsTwo" with a single passkey (passkey-only sign-in needs two), "lastMethod" with nothing else.
 */
type PasswordRemoval = "remove" | "passkeyOnly" | "needsTwo" | "lastMethod";

function passwordRemoval(passkeys: number | undefined, linked: boolean | undefined): PasswordRemoval {
  if (linked !== false || passkeys === undefined) return "remove";
  if (passkeys >= 2) return "passkeyOnly";
  return passkeys === 1 ? "needsTwo" : "lastMethod";
}

function passkeyAddError(t: SecurityT, tc: TFunction, err: unknown, max: number): string {
  if (err instanceof DOMException && err.name === "InvalidStateError") return t("security.passkeys.exists");
  if (isApiError(err, "passkey_exists")) return t("security.passkeys.exists");
  if (isApiError(err, "passkey_limit")) return t("security.passkeys.limit", { max });
  if (isApiError(err, "passkey_invalid")) return t("security.passkeys.invalid");
  if (isApiError(err, "challenge_invalid")) return t("security.passkeys.expired");
  if (isApiError(err, "passkeys_unavailable")) return unavailableText(t, String(err.body?.reason ?? ""));
  return errorMessage(tc, err);
}

function unavailableText(t: SecurityT, reason: string): string {
  if (reason === "ip_host") return t("security.passkeys.unavailable_ip_host");
  if (reason === "insecure_origin") return t("security.passkeys.unavailable_insecure_origin");
  return t("security.passkeys.unavailable_no_public_url");
}

type Dialog = { kind: "add" } | { kind: "rename"; passkey: OwnPasskey } | { kind: "remove"; passkey: OwnPasskey };

function PasskeysSection({ quiet }: { quiet: boolean }) {
  const { t: tc } = useTranslation();
  const { t } = useTranslation();
  const notify = useNotify();
  const list = usePasskeys();
  const add = useAddPasskey();
  const rename = useRenamePasskey();
  const revoke = useRevokePasskey();
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [name, setName] = useState("");
  const [nameError, setNameError] = useState<string>();
  const [dialogError, setDialogError] = useState<string>();
  const [error, setError] = useState<string>();
  // A fresh confirmation the server asked for before repeating an add (KIN-171). A removal from the Mini App (KIN-177)
  // answers 403 step_up_required, which the shell confirms and repeats (KIN-442).
  const [stepUp, setStepUp] = useState<{ scope: string; name: string } | null>(null);
  const addRef = useRef<HTMLButtonElement>(null);
  const nameRef = useRef<HTMLInputElement>(null);
  const data = useShownData(list);
  const max = data?.max ?? 10;

  const close = useCallback(() => {
    setDialog(null);
    setNameError(undefined);
    setDialogError(undefined);
  }, []);
  const closeStepUp = useCallback(() => setStepUp(null), []);
  closeWhenRefused(list, dialog !== null, close);
  closeWhenRefused(list, stepUp !== null, closeStepUp);

  function open(d: Dialog) {
    setError(undefined);
    setName(d.kind === "rename" ? d.passkey.name : "");
    setDialog(d);
  }

  function checkedName(): string | null {
    const n = name.trim();
    if (!n) setNameError(tc("form.enter.passkeyName"));
    else if ([...n].length > MAX_NAME) setNameError(t("security.passkeys.nameTooLong"));
    else return n;
    nameRef.current?.focus();
    return null;
  }

  async function create(n: string) {
    setError(undefined);
    try {
      await add.mutateAsync(n);
      close();
      notify(t("security.passkeys.added", { name: n }));
    } catch (err) {
      close();
      // KIN-171: the server wants a fresh confirmation of who you are; after the step-up the request is repeated.
      if (isApiError(err, "reauth_required")) {
        setStepUp({ scope: typeof err.body?.scope === "string" ? err.body.scope : "passkey:register", name: n });
      } else if (isPasskeyCancel(err)) notify(t("security.passkeys.cancelled"));
      else setError(passkeyAddError(t, tc, err, max));
      addRef.current?.focus();
    }
  }

  async function removePasskey(pk: OwnPasskey) {
    setError(undefined);
    try {
      await revoke.mutateAsync(pk.id);
      notify(t("security.passkeys.removed", { name: pk.name }));
    } catch (err) {
      setError(errorMessage(tc, err));
    }
    // The row (and its button, the dialog's opener) is gone: continue from the section's main action.
    addRef.current?.focus();
  }

  async function onConfirm() {
    if (!dialog || add.isPending || rename.isPending || revoke.isPending) return; // a double Enter sends once
    if (dialog.kind === "remove") {
      close();
      return void removePasskey(dialog.passkey);
    }
    const n = checkedName();
    if (n === null) return;
    if (dialog.kind === "add") return void create(n);
    try {
      await rename.mutateAsync({ id: dialog.passkey.id, name: n });
      close();
      notify(t("security.passkeys.renamed", { name: n }));
    } catch (err) {
      if (isApiError(err, "validation")) setNameError(t("security.passkeys.nameTooLong"));
      else setDialogError(errorMessage(tc, err));
    }
  }

  // KIN-456: the Telegram webviews have WebAuthn but refuse to create a passkey for our RP ID (spike KIN-444).
  const miniApp = useInMiniApp();
  const canCreate = !miniApp && webauthnCreateSupported();
  const full = !!data && data.passkeys.length >= data.max;
  const addButton =
    data && data.available && canCreate && !full ? (
      <Button ref={addRef} variant={quiet ? "secondary" : "primary"} icon={<PasskeyIcon />} onClick={() => open({ kind: "add" })}>
        {t("security.passkeys.add")}
      </Button>
    ) : null;

  let body;
  if (list.isPending) body = <Loading />;
  else if (!data) body = <ErrorState message={errorMessage(tc, list.error)} onRetry={() => void list.refetch()} />;
  else {
    const d = data;
    body = (
      <>
        {miniApp ? (
          <p className="muted">{t("security.passkeys.miniApp")}</p>
        ) : !canCreate ? (
          <p className="muted">{t("security.passkeys.unsupported")}</p>
        ) : !d.available ? (
          <p className="muted">{unavailableText(t, d.unavailableReason ?? "")}</p>
        ) : full ? (
          <p className="muted">{t("security.passkeys.limit", { max: d.max })}</p>
        ) : null}
        {d.passkeys.length === 0 ? (
          <EmptyState title={t("security.passkeys.emptyTitle")} mood="none" level={3}>
            <p>{t("security.passkeys.emptyText")}</p>
          </EmptyState>
        ) : (
          <ul className="plain-list passkey-list" aria-label={t("security.passkeys.listLabel")}>
            {d.passkeys.map((pk) => (
              <PasskeyRow key={pk.id} passkey={pk} onRename={() => open({ kind: "rename", passkey: pk })} onRemove={() => open({ kind: "remove", passkey: pk })} />
            ))}
          </ul>
        )}
      </>
    );
  }

  const nameField = (
    <form
      noValidate
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void onConfirm();
      }}
    >
      <FormAlert message={dialogError} />
      <TextField
        ref={nameRef}
        label={t("security.passkeys.name")}
        hint={t("security.passkeys.nameHint")}
        error={nameError}
        autoComplete="off"
        maxLength={MAX_NAME * 2}
        value={name}
        onChange={(e) => {
          setName(e.target.value);
          setNameError(undefined);
        }}
      />
    </form>
  );

  return (
    <Card flat title={t("security.passkeys.title")} actions={addButton} className="security-section">
      <Intro text={t("security.passkeys.intro")} more={t("security.passkeys.introMore")} />
      <FormAlert message={error} />
      {body}
      {dialog?.kind === "add" && (
        <ConfirmDialog
          tone="primary"
          title={t("security.passkeys.addTitle")}
          text={t("security.passkeys.addText")}
          confirmLabel={add.isPending ? t("security.passkeys.adding") : t("security.passkeys.addConfirm")}
          cancelLabel={t("security.passkeys.cancel")}
          busy={add.isPending}
          initialFocus={nameRef}
          onConfirm={() => void onConfirm()}
          onCancel={close}
        >
          {nameField}
        </ConfirmDialog>
      )}
      {dialog?.kind === "rename" && (
        <ConfirmDialog
          tone="primary"
          title={t("security.passkeys.renameTitle", { name: dialog.passkey.name })}
          text={t("security.passkeys.nameHint")}
          confirmLabel={t("security.passkeys.renameConfirm")}
          cancelLabel={t("security.passkeys.cancel")}
          busy={rename.isPending}
          initialFocus={nameRef}
          onConfirm={() => void onConfirm()}
          onCancel={close}
        >
          {nameField}
        </ConfirmDialog>
      )}
      {dialog?.kind === "remove" && (
        <ConfirmDialog
          title={t("security.passkeys.removeTitle", { name: dialog.passkey.name })}
          text={t("security.passkeys.removeText")}
          confirmLabel={t("security.passkeys.remove")}
          cancelLabel={t("security.passkeys.keep")}
          busy={revoke.isPending}
          onConfirm={() => void onConfirm()}
          onCancel={close}
        />
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("security.passkeys.confirmAction")}
          onCancel={closeStepUp}
          onGranted={() => {
            const s = stepUp;
            setStepUp(null);
            void create(s.name);
          }}
        />
      )}
    </Card>
  );
}

function PasskeyRow({ passkey: pk, onRename, onRemove }: { passkey: OwnPasskey; onRename: () => void; onRemove: () => void }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  return (
    <li className="passkey-item">
      <div className="passkey-main">
        <div className="row passkey-title">
          <span className="passkey-name">{pk.name}</span>
          <span className="muted">{pk.backedUp ? t("security.passkeys.synced") : t("security.passkeys.deviceBound")}</span>
          {pk.suspectedClone && <Badge tone="danger">{t("security.passkeys.clone")}</Badge>}
        </div>
        <p className="passkey-meta">
          {t("security.passkeys.created", { date: formatDateTime(pk.createdAt, lng) })}
          {" · "}
          {pk.lastUsedAt ? t("security.passkeys.lastUsed", { date: formatDateTime(pk.lastUsedAt, lng) }) : t("security.passkeys.neverUsed")}
        </p>
        {pk.suspectedClone && <p className="passkey-warning">{t("security.passkeys.cloneText")}</p>}
      </div>
      <div className="passkey-actions">
        <Button size="sm" variant="ghost" aria-label={t("security.passkeys.renameLabel", { name: pk.name })} onClick={onRename}>
          {t("security.passkeys.rename")}
        </Button>
        <Button size="sm" variant="danger" aria-label={t("security.passkeys.removeLabel", { name: pk.name })} onClick={onRemove}>
          {t("security.passkeys.remove")}
        </Button>
      </div>
    </li>
  );
}

function PasswordSection({ hasPassword, removal, passkeys, linked, outranked, onTyped }: {
  hasPassword: boolean;
  removal: PasswordRemoval;
  passkeys: number | undefined;
  linked: boolean | undefined;
  outranked: boolean;
  onTyped: (typed: boolean) => void;
}) {
  const { t: tc } = useTranslation();
  const { t } = useTranslation();
  const notify = useNotify();
  const remove = useRemovePassword();
  const qc = useQueryClient();
  const [round, setRound] = useState(0); // remount the form to clear the fields after a change
  const [confirm, setConfirm] = useState(false);
  const [current, setCurrent] = useState("");
  const [fieldError, setFieldError] = useState<string>();
  const [dialogError, setDialogError] = useState<string>();
  const [error, setError] = useState<string>();
  const currentRef = useRef<HTMLInputElement>(null);
  const removeRef = useRef<HTMLButtonElement>(null);
  const passkeyOnly = removal === "passkeyOnly";
  // Without a password and a Telegram link the account signs in with passkeys only (KIN-443).
  const passkeyOnlyNow = !hasPassword && linked === false && !!passkeys;

  const close = useCallback(() => {
    setConfirm(false);
    setCurrent("");
    setFieldError(undefined);
    setDialogError(undefined);
  }, []);

  async function onRemove() {
    if (remove.isPending) return; // a double Enter must not spend two attempts
    if (!current) {
      setFieldError(tc("form.enter.currentPassword"));
      currentRef.current?.focus();
      return;
    }
    try {
      await remove.mutateAsync({ currentPassword: current });
      close();
      setRound((r) => r + 1);
      notify(t(passkeyOnly ? "security.password.passkeyOnlyOn" : "security.password.removed"));
    } catch (err) {
      if (isApiError(err, "invalid_credentials")) {
        setFieldError(t("security.password.wrong"));
        currentRef.current?.focus();
      } else if (isApiError(err, "password_not_set")) {
        // Removed meanwhile in another session: reload the account so the section offers setting one.
        close();
        void qc.invalidateQueries({ queryKey: identityKeys.me });
      } else if (isApiError(err, "last_sign_in_method") || isApiError(err, "passkey_only_needs_two")) {
        close();
        setError(errorMessage(tc, err));
        removeRef.current?.focus();
      } else setDialogError(errorMessage(tc, err));
    }
  }

  return (
    <Card flat title={hasPassword ? tc("account.title") : tc("account.firstTitle")} className="security-section">
      {passkeyOnlyNow && <p>{t("security.password.passkeyOnlyStatus")}</p>}
      {passkeyOnlyNow && passkeys === 1 && <p className="warning">{t("security.password.onlyOnePasskey")}</p>}
      {!hasPassword && <p>{tc("account.firstIntro")}</p>}
      <FormAlert message={error} />
      <ChangePasswordForm
        key={round}
        temporary={false}
        quiet
        outranked={outranked}
        onTyped={onTyped}
        firstPassword={!hasPassword}
        onDone={(wasFirst) => {
          notify(wasFirst ? tc("account.firstSet") : tc("account.changed"));
          setRound((r) => r + 1);
        }}
      />
      {hasPassword &&
        (removal === "remove" || passkeyOnly ? (
          <div className="security-remove">
            <p className="muted">{t(passkeyOnly ? "security.password.passkeyOnlyHint" : "security.password.removeHint")}</p>
            <Button ref={removeRef} variant="danger" onClick={() => setConfirm(true)}>
              {t(passkeyOnly ? "security.password.passkeyOnly" : "security.password.remove")}
            </Button>
          </div>
        ) : (
          <p className="security-remove muted">{t(removal === "needsTwo" ? "security.password.needsTwo" : "security.password.lastMethod")}</p>
        ))}
      {confirm && (
        <ConfirmDialog
          title={t(passkeyOnly ? "security.password.passkeyOnlyTitle" : "security.password.removeTitle")}
          text={t(passkeyOnly ? "security.password.passkeyOnlyText" : "security.password.removeText")}
          confirmLabel={t(passkeyOnly ? "security.password.passkeyOnly" : "security.password.remove")}
          cancelLabel={t("security.password.keep")}
          busy={remove.isPending}
          initialFocus={currentRef}
          onConfirm={() => void onRemove()}
          onCancel={close}
        >
          <form
            noValidate
            onSubmit={(e: FormEvent) => {
              e.preventDefault();
              void onRemove();
            }}
          >
            <AccountName />
            <FormAlert message={dialogError} />
            <PasswordField
              ref={currentRef}
              id="remove-password"
              name="password"
              label={t("security.password.current")}
              error={fieldError}
              autoComplete="current-password"
              value={current}
              onChange={(e) => {
                setCurrent(e.target.value);
                setFieldError(undefined);
              }}
            />
            {/* The dialog's own button is outside the form: without one here, Enter does nothing beside a second field. */}
            <Input type="submit" hidden />
          </form>
        </ConfirmDialog>
      )}
    </Card>
  );
}
