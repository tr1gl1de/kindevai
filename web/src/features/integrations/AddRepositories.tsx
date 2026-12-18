import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { Project, ProjectRepository } from "../../api/types";
import { Button } from "../../ui/Button";
import { TextField } from "../../ui/Field";
import { Loading } from "../../ui/feedback";
import { FilterText } from "../../ui/FilterBar";
import { FormDialog } from "../../ui/FormDialog";
import { errorMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useUnsavedChanges } from "../../ui/unsaved";
import { useAddRepositories, useIntegrations, useReachableRepositories } from "./api";
import { ChoiceList, type Choice } from "./ChoiceList";
import { fieldError } from "./fieldError";

const fields = ["repositories", "owner", "name", "integrationBranch"] as const;
/** The server's limit for one request. */
const MAX_AT_ONCE = 50;
const SEARCH_FROM = 8;

/** Registers repositories (KIN-324): ticked in the GitHub App's list, or one typed by hand. All are added, or none. */
export function AddRepositories({ project, registered, onDone }: { project: Project; registered: ProjectRepository[]; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const add = useAddRepositories(project.id);
  const reachable = useReachableRepositories(); // KIN-280: choose instead of typing
  const github = useIntegrations();
  const { errors, show, clear, register, count } = useFieldErrors(fields);
  const [chosen, setChosen] = useState<string[]>([]);
  const [typed, setTyped] = useState({ owner: "", name: "" });
  const [branch, setBranch] = useState("dev");
  const [query, setQuery] = useState("");
  const [typing, setTyping] = useState(false);
  const [formError, setFormError] = useState<string>();

  const list = reachable.data?.filter((r) => !r.archived) ?? [];
  const byHand = typing || (!reachable.isPending && list.length === 0);
  // Nothing to choose from, and no App that works. With a list on screen GitHub has answered: the two must not disagree.
  const check = github.data?.github?.check.status;
  const blind = github.isSuccess && !reachable.isPending && list.length === 0 && check !== "ok" && check !== "pending";
  const dirty = byHand ? typed.owner.trim() !== "" || typed.name.trim() !== "" : chosen.length > 0;
  useUnsavedChanges(dirty); // the link to the GitHub connection leaves the page
  const here = new Set(registered.map((r) => r.fullName.toLowerCase()));
  const choices = list
    .filter((r) => r.fullName.toLowerCase().includes(query.toLowerCase()))
    .map((r): Choice => {
      const added = here.has(r.fullName.toLowerCase());
      return { id: r.fullName, title: r.fullName, disabled: added, note: added ? t("repositories.alreadyHere") : undefined };
    });
  const unseen = chosen.filter((id) => !choices.some((c) => c.id === id)).length; // ticked, then hidden by the search

  async function submit() {
    setFormError(undefined);
    const missing: Partial<Record<(typeof fields)[number], string>> = {};
    if (byHand) {
      if (!typed.owner.trim()) missing.owner = t("form.enter.owner");
      if (!typed.name.trim()) missing.name = t("form.enter.repoName");
    } else if (chosen.length === 0) missing.repositories = t("repositories.chooseSome");
    else if (chosen.length > MAX_AT_ONCE) missing.repositories = t("validation.too_many_repositories");
    if (Object.keys(missing).length) return show(missing);
    const names = byHand ? [`${typed.owner.trim()}/${typed.name.trim()}`] : chosen;
    try {
      const { repositories } = await add.mutateAsync(
        names.map((full) => ({ owner: full.slice(0, full.indexOf("/")), name: full.slice(full.indexOf("/") + 1), integrationBranch: branch.trim() })),
      );
      notify(repositories.length === 1 ? t("integrations.repoAdded", { repo: repositories[0]!.fullName }) : t("repositories.added", { count: repositories.length }));
      onDone();
    } catch (err) {
      if (!isApiError(err)) return setFormError(errorMessage(t, err));
      const repo = typeof err.body?.repository === "string" ? err.body.repository : "";
      const place = byHand ? "name" : "repositories";
      if (err.code === "repository_exists") show({ [place]: byHand ? t("integrations.repoExists") : t("repositories.existsElsewhere", { repo }) });
      else if (err.code === "validation" && err.field === "integrationBranch") show({ integrationBranch: fieldError(t, err.detail, "integrationBranch") });
      else if (err.code === "validation" && byHand && (err.field === "owner" || err.field === "name")) show({ [err.field]: fieldError(t, err.detail) });
      else if (err.code === "validation" && !byHand) show({ repositories: [repo, fieldError(t, err.detail)].filter(Boolean).join(": ") });
      else setFormError(errorMessage(t, err));
    }
  }

  const plain = { autoCapitalize: "none", autoComplete: "off", spellCheck: false };
  return (
    <FormDialog
      title={t("integrations.addRepositories")}
      saveLabel={byHand || chosen.length < 2 ? t("integrations.addRepository") : t("repositories.addCount", { count: chosen.length })}
      dirty={dirty}
      saving={add.isPending}
      error={count > 1 ? t("form.summary", { count }) : formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      {reachable.isPending && <Loading />}
      {blind && (
        // Said before typing, not found out afterwards: without a working App nothing can be read (Nielsen 5).
        <p className="warning">
          {t(github.data?.github ? "repositories.githubNotWorking" : "repositories.githubMissing")} <Link to="/integrations#github-title">{t("repositories.openGithub")}</Link>
        </p>
      )}
      {byHand &&
        (["owner", "name"] as const).map((f) => (
          <TextField
            key={f}
            ref={register(f)}
            label={t(f === "owner" ? "integrations.owner" : "integrations.repository")}
            hint={f === "owner" ? t("integrations.ownerHint") : undefined}
            error={errors[f]}
            {...plain}
            value={typed[f]}
            onChange={(e) => {
              setTyped((v) => ({ ...v, [f]: e.target.value }));
              clear(f);
            }}
          />
        ))}
      {!byHand && !reachable.isPending && (
        <>
          {list.length > SEARCH_FROM && (
            // `form` of nothing: Enter searches, it does not save the form around the field.
            <FilterText type="search" form="none" label={t("repositories.search")} value={query} onChange={setQuery} />
          )}
          <ChoiceList
            ref={register("repositories")}
            kind="checkbox"
            label={t("repositories.fromGithub")}
            choices={choices}
            selected={[...chosen, ...choices.filter((c) => c.disabled).map((c) => c.id)]}
            error={errors.repositories}
            onChange={(id, on) => {
              setChosen((v) => (on ? [...v, id] : v.filter((x) => x !== id)));
              clear("repositories");
            }}
          />
          {choices.length === 0 && <p className="muted">{t("repositories.noMatch", { query })}</p>}
          <p className="muted small" aria-live="polite">
            {t("repositories.chosen", { count: chosen.length })}
            {unseen > 0 && ` ${t("repositories.chosenHidden", { count: unseen })}`}
          </p>
        </>
      )}
      {list.length > 0 && (
        <Button variant="ghost" size="sm" className="choice-other" onClick={() => setTyping(!typing)}>
          {t(typing ? "repositories.fromList" : "repositories.byHand")}
        </Button>
      )}
      <TextField
        ref={register("integrationBranch")}
        label={t("integrations.integrationBranch")}
        hint={t("repositories.branchHint")}
        error={errors.integrationBranch}
        {...plain}
        value={branch}
        onChange={(e) => {
          setBranch(e.target.value);
          clear("integrationBranch");
        }}
      />
    </FormDialog>
  );
}
