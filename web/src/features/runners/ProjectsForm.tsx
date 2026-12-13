import { useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { Runner } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { FormFooter } from "../../ui/FormFooter";
import { errorMessage, validationMessage } from "../../ui/errors";
import { EmptyState, ErrorState, Loading } from "../../ui/feedback";
import { useProjects } from "../projects/api";
import "./runners.css";

/** Explicit project list: approval of a pending runner, or a change of an approved/disabled one. */
export function ProjectsForm({ runner, busy, onSubmit, headingLevel = 2, preselect }: {
  runner: Runner;
  busy: boolean;
  onSubmit: (ids: string[]) => Promise<void>;
  /** KIN-186: the card heading's level (h2 on the machine's page, h3 inside a setup step). */
  headingLevel?: 2 | 3;
  /** A project ticked from the start, besides the runner's own (the setup guide, KIN-282). */
  preselect?: string;
}) {
  const Heading = headingLevel === 2 ? "h2" : "h3";
  const { t } = useTranslation();
  const projects = useProjects();
  const [chosen, setChosen] = useState<Set<string>>(() => new Set([...runner.projects.map((p) => p.id), ...(preselect ? [preselect] : [])]));
  const [error, setError] = useState<string>();
  const first = useRef<HTMLInputElement>(null);
  const pending = runner.status === "pending";
  const dirty = chosen.size !== runner.projects.length || runner.projects.some((p) => !chosen.has(p.id));

  if (projects.isPending) return <Loading />;
  if (projects.isError) return <ErrorState message={errorMessage(t, projects.error)} onRetry={() => void projects.refetch()} />;
  if (projects.data.length === 0) {
    return (
      <EmptyState title={t("runners.noProjectsYet")}>
        <Link className={buttonClass()} to="/projects">
          {t("runners.toProjects")}
        </Link>
      </EmptyState>
    );
  }

  async function submit(ev: FormEvent) {
    ev.preventDefault();
    if (chosen.size === 0) {
      setError(t("runners.chooseProject"));
      first.current?.focus();
      return;
    }
    setError(undefined);
    try {
      await onSubmit([...chosen]);
    } catch (err) {
      setError(isApiError(err, "validation") ? (validationMessage(t, err.detail) ?? t("errors.unknown")) : errorMessage(t, err));
    }
  }

  const toggle = (id: string) => {
    setChosen((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
    setError(undefined);
  };

  return (
    <form noValidate onSubmit={(e) => void submit(e)} className="card form-card page-section" aria-labelledby="projects-legend">
      <Heading id="projects-legend">{t("runners.projectsLegend")}</Heading>
      <fieldset aria-labelledby="projects-legend" aria-invalid={error ? true : undefined} aria-describedby="projects-hint projects-error">
        <p id="projects-hint" className="field-hint">
          {t("runners.projectsHint")}
        </p>
        {projects.data.map((p, i) => (
          <label key={p.id} className="check">
            <input ref={i === 0 ? first : undefined} type="checkbox" checked={chosen.has(p.id)} onChange={() => toggle(p.id)} />
            <span>{p.name}</span>
          </label>
        ))}
        <p id="projects-error" className="field-error" role="alert" hidden={!error}>
          {error}
        </p>
      </fieldset>
      {pending ? (
        <div className="form-actions">
          <Button type="submit" variant="primary" loading={busy} loadingText={t("form.submitting")}>
            {t("runners.approve")}
          </Button>
        </div>
      ) : (
        <FormFooter dirty={dirty} saving={busy} label={t("runners.saveProjects")} />
      )}
    </form>
  );
}
