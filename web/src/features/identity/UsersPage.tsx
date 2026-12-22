import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { Account } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { Menu } from "../../ui/Menu";
import { CopyButton } from "../../ui/CopyButton";
import { TextField } from "../../ui/Field";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage, useShownData, validationMessage } from "../../ui/errors";
import { closeWhenRefused, isRefused } from "../../ui/refusal";
import { useFieldErrors } from "../../ui/form";
import { FormDialog } from "../../ui/FormDialog";
import { useNotify } from "../../ui/notify";
import { PageHeader } from "../../ui/PageHeader";
import { useCreateUser, useResetPassword, useSetDisabled, useUsers } from "./accountsApi";
import { InvitationsSection } from "./InvitationsSection";

type Confirm = { kind: "disable" | "reset"; user: Account } | null;

/** Owner-only account management: create, disable/enable, reset password. */
export function UsersPage() {
  const { t } = useTranslation();
  const notify = useNotify();
  const users = useUsers(true);
  const setDisabled = useSetDisabled();
  const reset = useResetPassword();
  const [confirm, setConfirm] = useState<Confirm>(null);
  const [secret, setSecret] = useState<{ login: string; password: string } | null>(null);
  const [actionError, setActionError] = useState<string>();
  const [adding, setAdding] = useState<"invite" | "account">();
  const data = useShownData(users);
  const failed = !data && users.isError;
  const gone = isRefused(users); // the right is gone: nothing to act on, nothing open
  closeWhenRefused(users, confirm !== null, () => setConfirm(null));
  closeWhenRefused(users, adding !== undefined, () => setAdding(undefined));
  closeWhenRefused(users, secret !== null, () => setSecret(null));

  async function run(c: NonNullable<Confirm>) {
    setActionError(undefined);
    try {
      if (c.kind === "disable") {
        await setDisabled.mutateAsync({ id: c.user.id, disabled: true });
        notify(t("users.disabledDone", { login: c.user.login }));
      } else {
        const r = await reset.mutateAsync(c.user.id);
        reset.reset(); // drop the response (with the password) from the mutation
        setSecret({ login: c.user.login, password: r.temporaryPassword });
      }
    } catch (err) {
      setActionError(errorMessage(t, err));
    } finally {
      setConfirm(null);
    }
  }

  async function enable(u: Account) {
    setActionError(undefined);
    try {
      await setDisabled.mutateAsync({ id: u.id, disabled: false });
      notify(t("users.enabledDone", { login: u.login }));
    } catch (err) {
      setActionError(errorMessage(t, err));
    }
  }

  const columns: Column<Account>[] = [
    { key: "login", header: t("users.login"), render: (u) => u.login, sortValue: (u) => u.login },
    { key: "role", inList: "facts", header: t("users.role"), render: (u) => t(`users.role_${u.role}`) },
    {
      key: "status",
      inList: "status",
      header: t("users.status"),
      render: (u) => (
        <Badge tone={u.disabled || u.mustChangePassword ? "neutral" : "success"}>
          {u.disabled ? t("users.disabled") : u.mustChangePassword ? t("users.mustChange") : t("users.active")}
        </Badge>
      ),
    },
    {
      key: "actions",
      inList: "actions",
      header: t("users.actions"),
      render: (u) =>
        u.role !== "owner" && (
          <div className="row-actions">
            {u.disabled && (
              <Button variant="ghost" size="sm" aria-label={t("users.enableLabel", { login: u.login })} onClick={() => void enable(u)}>
                {t("users.enable")}
              </Button>
            )}
            <Menu
              label={t("users.actionsFor", { login: u.login })}
              items={[
                { id: "reset", label: t("users.reset"), disabled: secret !== null, onSelect: () => setConfirm({ kind: "reset", user: u }) },
                ...(u.disabled
                  ? []
                  : [{ id: "disable", label: t("users.disable"), danger: true, onSelect: () => setConfirm({ kind: "disable", user: u }) }]),
              ]}
            />
          </div>
        ),
    },
  ];

  const invite = (
    <Button variant="primary" onClick={() => setAdding("invite")}>
      {t("users.inviteAction")}
    </Button>
  );

  return (
    <>
      <PageHeader
        title={t("users.title")}
        secondary={
          !gone && (
            <Button disabled={secret !== null} onClick={() => setAdding("account")}>
              {t("users.new")}
            </Button>
          )
        }
        action={!gone && data?.length !== 1 && invite}
      />
      <p className="muted">{t("users.intro")}</p>
      {secret && <TemporaryPassword key={secret.password} {...secret} onDone={() => setSecret(null)} />}
      <FormAlert message={actionError} />
      <DataTable
        caption={t("users.title")}
        columns={columns}
        rows={data}
        rowKey={(u) => u.id}
        error={failed && <ErrorState message={errorMessage(t, users.error)} onRetry={() => void users.refetch()} />}
      />
      {data?.length === 1 && (
        <EmptyState
          title={t("users.onlyYouTitle")}
          action={invite}
        >
          <p>{t("users.onlyYouText")}</p>
        </EmptyState>
      )}
      {confirm && (
        <ConfirmDialog
          title={t(confirm.kind === "disable" ? "users.disableTitle" : "users.resetTitle", { login: confirm.user.login })}
          text={t(confirm.kind === "disable" ? "users.disableText" : "users.resetText")}
          confirmLabel={t(confirm.kind === "disable" ? "users.disable" : "users.reset")}
          cancelLabel={t("users.cancel")}
          busy={setDisabled.isPending || reset.isPending}
          onConfirm={() => void run(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
      <InvitationsSection inviting={adding === "invite"} onInvited={() => setAdding(undefined)} />
      {adding === "account" && (
        <NewUser
          onClose={() => setAdding(undefined)}
          onCreated={(login, password) => {
            setSecret({ login, password });
            setAdding(undefined);
          }}
        />
      )}
    </>
  );
}

function NewUser({ onClose, onCreated }: { onClose: () => void; onCreated: (login: string, password: string) => void }) {
  const { t } = useTranslation();
  const create = useCreateUser();
  const { errors, show, clear, register } = useFieldErrors(["login"] as const);
  const [login, setLogin] = useState("");
  const [formError, setFormError] = useState<string>();

  async function submit() {
    setFormError(undefined);
    if (!/^[a-z0-9][a-z0-9._-]{2,63}$/.test(login.trim().toLowerCase())) {
      show({ login: t("validation.login_format") });
      return;
    }
    try {
      const r = await create.mutateAsync({ login: login.trim() });
      create.reset(); // drop the response (with the password) from the mutation
      onCreated(r.user?.login ?? login.trim(), r.temporaryPassword);
    } catch (err) {
      if (isApiError(err, "login_taken")) show({ login: t("users.loginTaken") });
      else if (isApiError(err, "validation")) show({ login: validationMessage(t, err.detail) ?? t("errors.unknown") });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog title={t("users.new")} saveLabel={t("users.create")} size="sm" dirty={login !== ""} saving={create.isPending} error={formError} onSubmit={() => void submit()} onClose={onClose}>
      <p>{t("users.newText")}</p>
      <TextField
        ref={register("login")}
        label={t("users.login")}
        hint={t("users.loginHint")}
        error={errors.login}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        value={login}
        onChange={(e) => {
          setLogin(e.target.value);
          clear("login");
        }}
      />
    </FormDialog>
  );
}

/** The one-time display of a generated password, with copy and an explicit "Done" that removes it. */
function TemporaryPassword({ login, password, onDone }: { login: string; password: string; onDone: () => void }) {
  const { t } = useTranslation();
  const title = t("users.tempTitle", { login });
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []); // announce and bring the one-time secret into view
  return (
    <section className="card secret" aria-label={title}>
      <h2 ref={heading} tabIndex={-1}>
        {title}
      </h2>
      <p>{t("users.tempText", { login })}</p>
      <p>
        <code className="secret-value">{password}</code>
      </p>
      <div className="form-actions">
        <CopyButton text={password} failedHint={t("users.copyFailed")} />
        <Button variant="primary" onClick={onDone}>
          {t("users.done")}
        </Button>
      </div>
    </section>
  );
}
