import { useEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { Me, Project } from "../../api/types";
import { TextField } from "../../ui/Field";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage, validationMessage } from "../../ui/errors";
import { useFieldErrors, type FieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { slugify, useCreateProject, useProjects } from "./api";
import { YouTrackOffer } from "../integrations/YouTrackOffer";
import { RoleLabel } from "./RoleLabel";
import { Skeleton } from "../../ui/Skeleton";

export function ProjectsPage({ me }: { me: Me }) {
  const { t } = useTranslation();
  const projects = useProjects();
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<Project>();
  const isOwner = me.role === "owner";
  const empty = projects.data?.length === 0;
  const newButton = useRef<HTMLButtonElement>(null); // the heading button, or the empty state's while there is no project
  const wasCreating = useRef(false);
  useEffect(() => {
    // When the form closes (created or cancelled), focus returns to the button that opened it.
    if (wasCreating.current && !creating) newButton.current?.focus();
    wasCreating.current = creating;
  }, [creating]);

  return (
    <>
      <PageHeader
        title={t("projects.title")}
        action={
          isOwner && !creating && !empty && (
            <button ref={newButton} type="button" className="button primary" onClick={() => setCreating(true)}>
              {t("projects.new")}
            </button>
          )
        }
      />
      {creating && <NewProjectForm
          onDone={(p) => {
            setCreated(p);
            setCreating(false);
          }}
          onCancel={() => setCreating(false)} />}
      {created && !creating && <YouTrackOffer key={created.id} project={created} />}
      {projects.isPending && <Skeleton variant="table" columns={3} />}
      {projects.isError && <ErrorState message={errorMessage(t, projects.error)} onRetry={() => void projects.refetch()} />}
      {empty && !creating && (
        <EmptyState
          title={t("projects.emptyTitle")}
          action={
            isOwner && (
              <button ref={newButton} type="button" className="button primary" onClick={() => setCreating(true)}>
                {t("projects.emptyAction")}
              </button>
            )
          }
        >
          <p>{isOwner ? t("projects.emptyOwner") : t("projects.emptyMember")}</p>
        </EmptyState>
      )}
      {projects.data && projects.data.length > 0 && (
        <ul className="project-list">
          {projects.data.map((p) => (
            <li key={p.id} className="card">
              <Link to={`/projects/${encodeURIComponent(p.id)}`} className="project-link">
                {p.name}
              </Link>
              <span className="muted">{p.slug}</span>
              <RoleLabel role={p.myRole} />
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

const fields = ["name", "slug"] as const;
type F = (typeof fields)[number];

/** Creates a project; onCancel adds a Cancel button (the setup guide has none: it offers Skip instead). */
export function NewProjectForm({ onDone, onCancel }: { onDone: (project: Project) => void; onCancel?: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const create = useCreateProject();
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [slugEdited, setSlugEdited] = useState(false);
  const [formError, setFormError] = useState<string>();
  const nameRef = useRef<HTMLInputElement | null>(null);
  // The form opens on the user's request, so moving focus into it is expected (no autofocus on page load).
  useEffect(() => nameRef.current?.focus(), []);

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    const e: FieldErrors<F> = {};
    if (!name.trim()) e.name = t("validation.name_format");
    if (!/^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])$/.test(slug)) e.slug = t("validation.slug_format");
    if (Object.keys(e).length) {
      show(e);
      setFormError(t("form.summary", { count: Object.keys(e).length }));
      return;
    }
    try {
      const p = await create.mutateAsync({ name: name.trim(), slug });
      notify(t("projects.created", { name: p.name }));
      onDone(p);
    } catch (err) {
      if (isApiError(err, "slug_taken")) show({ slug: t("validation.slug_taken") });
      else if (isApiError(err, "validation") && (err.field === "name" || err.field === "slug"))
        show({ [err.field]: validationMessage(t, err.detail) ?? t("errors.unknown") });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <form noValidate onSubmit={onSubmit} aria-label={t("projects.new")} className="card form-card">
      <FormAlert message={formError} />
      <TextField
        ref={(el) => {
          register("name")(el);
          nameRef.current = el;
        }}
        label={t("projects.name")}
        error={errors.name}
        value={name}
        onChange={(e) => {
          setName(e.target.value);
          clear("name");
          if (!slugEdited) setSlug(slugify(e.target.value));
        }}
      />
      <TextField
        ref={register("slug")}
        label={t("projects.slug")}
        hint={t("projects.slugHint")}
        error={errors.slug}
        autoCapitalize="none"
        spellCheck={false}
        value={slug}
        onChange={(e) => {
          setSlug(e.target.value.toLowerCase());
          setSlugEdited(true);
          clear("slug");
        }}
      />
      <p className="field-hint">{t("projects.trackerHint")}</p>
      <div className="form-actions">
        <button type="submit" className="button primary" disabled={create.isPending}>
          {create.isPending ? t("form.submitting") : t("projects.create")}
        </button>
        {onCancel && (
          <button type="button" className="button" onClick={onCancel}>
            {t("projects.cancel")}
          </button>
        )}
      </div>
    </form>
  );
}
