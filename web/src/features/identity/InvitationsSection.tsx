import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { Invitation, ProjectRole } from "../../api/types";
import { useProjects } from "../projects/api";
import { Badge, type Tone } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { CopyButton } from "../../ui/CopyButton";
import { DataTable, type Column } from "../../ui/DataTable";
import { Dialog } from "../../ui/Dialog";
import { SelectField } from "../../ui/Field";
import { EmptyState, ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage, useShownData, validationMessage } from "../../ui/errors";
import { closeWhenRefused, isRefused } from "../../ui/refusal";
import { formatDateTime } from "../../ui/format";
import { useFieldErrors } from "../../ui/form";
import { FormDialog } from "../../ui/FormDialog";
import { Icon } from "../../ui/Icon";
import { projectsIcon } from "../../ui/icons";
import { useNotify } from "../../ui/notify";
import { invitationLink, useCreateInvitation, useInvitations, useRevokeInvitation } from "./invitationsApi";

const ttlOptions = [24, 72, 168] as const;
const TONE: Record<Invitation["state"], Tone> = { pending: "info", used: "success", revoked: "neutral", expired: "neutral" };

/**
 * Owner-only: one-time invitation links that let someone create their own account with a project role. The page's button
 * opens the form (`inviting`); the link itself is shown here, once.
 */
export function InvitationsSection({ inviting, onInvited }: { inviting: boolean; onInvited: () => void }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const invitations = useInvitations();
  const revoke = useRevokeInvitation();
  const [link, setLink] = useState<{ url: string; project: string; expiresAt: string } | null>(null);
  const [confirm, setConfirm] = useState<Invitation | null>(null);
  const [actionError, setActionError] = useState<string>();

  const data = useShownData(invitations);
  const failed = !data && invitations.isError;
  closeWhenRefused(invitations, confirm !== null, () => setConfirm(null));
  closeWhenRefused(invitations, link !== null, () => setLink(null));
  const gone = isRefused(invitations);
  useEffect(() => {
    if (gone && inviting) onInvited(); // the parent's state: not to be set during render
  }, [gone, inviting, onInvited]);

  async function runRevoke(inv: Invitation) {
    setActionError(undefined);
    try {
      await revoke.mutateAsync(inv.id);
      notify(t("invitations.revokedDone", { project: projectName(inv) }));
    } catch (err) {
      setActionError(errorMessage(t, err));
    } finally {
      setConfirm(null);
    }
  }

  const projectName = (inv: Invitation) => inv.projectName || t("invitations.deletedProject");
  const columns: Column<Invitation>[] = [
    { key: "project", header: t("invitations.project"), render: projectName },
    { key: "role", inList: "facts", header: t("invitations.role"), render: (inv) => t(`projects.role_${inv.role}`) },
    { key: "state", inList: "status", header: t("invitations.state"), render: (inv) => <Badge tone={TONE[inv.state]}>{t(`invitations.state_${inv.state}`)}</Badge> },
    { key: "expires", inList: "below", header: t("invitations.expires"), render: (inv) => formatDateTime(inv.expiresAt, i18n.language) },
    {
      key: "actions",
      inList: "actions",
      hideHeader: true,
      className: "cell-actions",
      header: t("invitations.actions"),
      render: (inv) =>
        inv.state === "pending" && (
          <Button size="sm" variant="ghost" aria-label={t("invitations.revokeLabel", { project: projectName(inv) })} onClick={() => setConfirm(inv)}>
            {t("invitations.revoke")}
          </Button>
        ),
    },
  ];
  return (
    <section aria-labelledby="invitations-heading" className="page-section">
      <h2 id="invitations-heading">{t("invitations.title")}</h2>
      <p className="muted">{t("invitations.intro")}</p>
      {link && <InvitationLink key={link.url} {...link} onDone={() => setLink(null)} />}
      <FormAlert message={actionError} />
      <DataTable
        caption={t("invitations.title")}
        columns={columns}
        rows={data}
        rowKey={(inv) => inv.id}
        listBelow={560}
        error={failed && <ErrorState message={errorMessage(t, invitations.error)} onRetry={() => void invitations.refetch()} />}
        empty={<p className="muted">{t("invitations.empty")}</p>}
      />
      {inviting && (
        <NewInvitation
          onClose={onInvited}
          onCreated={(l) => {
            setLink(l);
            onInvited();
          }}
        />
      )}
      {confirm && (
        <ConfirmDialog
          title={t("invitations.revokeTitle", { project: projectName(confirm) })}
          text={t("invitations.revokeText")}
          confirmLabel={t("invitations.revoke")}
          cancelLabel={t("users.cancel")}
          busy={revoke.isPending}
          onConfirm={() => void runRevoke(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
    </section>
  );
}

function NewInvitation({ onClose, onCreated }: { onClose: () => void; onCreated: (l: { url: string; project: string; expiresAt: string }) => void }) {
  const { t } = useTranslation();
  const projects = useProjects();
  const list = useShownData(projects);
  const create = useCreateInvitation();
  const { errors, show, clear, register } = useFieldErrors(["projectId", "role"] as const);
  const [projectId, setProjectId] = useState("");
  const [role, setRole] = useState<ProjectRole>("member");
  const [ttl, setTtl] = useState<number>(72);
  const [formError, setFormError] = useState<string>();

  if (!list || list.length === 0) {
    return (
      <Dialog title={t("invitations.new")} onClose={onClose}>
        {projects.isError && !list ? (
          <ErrorState message={errorMessage(t, projects.error)} onRetry={() => void projects.refetch()} />
        ) : projects.isPending ? (
          <Loading />
        ) : (
          <EmptyState title={t("invitations.noProjects")} mood="none">
            <Link className={buttonClass("primary")} to="/projects">
              <Icon of={projectsIcon} />
              {t("invitations.toProjects")}
            </Link>
          </EmptyState>
        )}
      </Dialog>
    );
  }

  async function submit() {
    setFormError(undefined);
    if (!projectId) {
      show({ projectId: t("invitations.chooseProject") });
      return;
    }
    try {
      const r = await create.mutateAsync({ projectId, role, ttlHours: ttl });
      create.reset(); // drop the response (with the token) from the mutation
      onCreated({ url: invitationLink(r.token), project: r.invitation.projectName, expiresAt: r.invitation.expiresAt });
    } catch (err) {
      if (isApiError(err, "validation") && err.field === "projectId") show({ projectId: validationMessage(t, err.detail) ?? t("errors.unknown") });
      else if (isApiError(err, "validation")) show({ role: validationMessage(t, err.detail) ?? t("errors.unknown") });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog title={t("invitations.new")} saveLabel={t("invitations.create")} size="sm" dirty={false} saving={create.isPending} error={formError} onSubmit={() => void submit()} onClose={onClose}>
      <SelectField
        ref={register("projectId")}
        label={t("invitations.project")}
        error={errors.projectId}
        value={projectId}
        onChange={(e) => {
          setProjectId(e.target.value);
          clear("projectId");
        }}
      >
        <option value="">{t("invitations.chooseProject")}</option>
        {list.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </SelectField>
      <SelectField
        ref={register("role")}
        label={t("invitations.role")}
        hint={t(`invitations.roleHint_${role}`)}
        error={errors.role}
        value={role}
        onChange={(e) => setRole(e.target.value as ProjectRole)}
      >
        <option value="member">{t("projects.role_member")}</option>
        <option value="project_admin">{t("projects.role_project_admin")}</option>
      </SelectField>
      <SelectField label={t("invitations.validFor")} value={ttl} onChange={(e) => setTtl(Number(e.target.value))}>
        {ttlOptions.map((h) => (
          <option key={h} value={h}>
            {t("invitations.ttl", { count: h / 24 })}
          </option>
        ))}
      </SelectField>
    </FormDialog>
  );
}

/** One-time display of the link; the token cannot be shown again. */
function InvitationLink({ url, project, expiresAt, onDone }: { url: string; project: string; expiresAt: string; onDone: () => void }) {
  const { t, i18n } = useTranslation();
  const title = t("invitations.linkTitle", { project });
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);
  return (
    <section className="card secret" aria-label={title}>
      <h3 ref={heading} tabIndex={-1}>
        {title}
      </h3>
      <p>{t("invitations.linkText", { date: formatDateTime(expiresAt, i18n.language) })}</p>
      <p>
        <code className="secret-value link">{url}</code>
      </p>
      <div className="form-actions">
        <CopyButton text={url} label={t("invitations.copyLink")} failedHint={t("invitations.copyFailed")} />
        <Button variant="primary" onClick={onDone}>
          {t("users.done")}
        </Button>
      </div>
    </section>
  );
}
