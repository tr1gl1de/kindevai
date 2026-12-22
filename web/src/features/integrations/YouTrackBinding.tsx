import { useEffect, useEffectEvent, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { BoardAccess, Project } from "../../api/types";
import { Button } from "../../ui/Button";
import { FormAlert, Loading } from "../../ui/feedback";
import { Radio, RadioGroup } from "../../ui/Choice";
import { TextField } from "../../ui/Field";
import { FilterText } from "../../ui/FilterBar";
import { FormDialog } from "../../ui/FormDialog";
import { RelativeTime } from "../../ui/RelativeTime";
import { errorMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useBindYouTrackProject, useRefreshYouTrackProjects, useYouTrackProjects } from "./api";
import { ChoiceList, type Choice } from "./ChoiceList";
import { fieldError } from "./fieldError";
import { youtrackCheckFailure } from "./youtrackCheck";
import { useShownData } from "../../ui/errors";
import { NotApplied } from "../../ui/NotApplied";

/** The choice that unlinks the project. */
const NONE = "";
/** From here on a list needs a search. */
const SEARCH_FROM = 8;

/**
 * Links the project to one of the YouTrack projects the token can see (KIN-322). The list is read again when the dialog
 * opens; a short name can also be typed, which is the only way while YouTrack does not answer.
 */
export function YouTrackBinding({ project, current, access = "members", onDone }: {
  project: Pick<Project, "id" | "name">;
  current: string;
  /** Who sees the issues of the current link. */
  access?: BoardAccess;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const bind = useBindYouTrackProject(project.id);
  const [query, setQuery] = useState("");
  const list = useYouTrackProjects(query);
  const refresh = useRefreshYouTrackProjects();
  const { errors, show, clear, register } = useFieldErrors(["shortName"] as const);
  const [shortName, setShortName] = useState(current);
  const [who, setWho] = useState(access);
  const [typing, setTyping] = useState(false);
  const [formError, setFormError] = useState<string>();

  const lookAgain = useEffectEvent(() => refresh.mutate());
  useEffect(() => lookAgain(), []);

  const unconnected = isApiError(list.error, "not_configured");
  const data = useShownData(list);
  const failed = list.isError && !data;
  const reading = refresh.isPending || data?.check.status === "pending";
  // Nothing to choose from: YouTrack is not connected or has not answered yet.
  const byHand = typing || (!!data && !data.readAt && !reading) || failed;

  async function submit() {
    setFormError(undefined);
    if (!current && !shortName.trim()) {
      show({ shortName: t("form.enter.shortName") });
      return;
    }
    try {
      const pi = await bind.mutateAsync(shortName.trim() ? { shortName: shortName.trim(), boardAccess: who } : { shortName: "" });
      notify(
        !pi.youtrackProject
          ? t("integrations.unbound", { project: project.name })
          : t(pi.youtrackLink === "unverified" ? "integrations.boundUnverified" : "integrations.bound", { project: project.name, shortName: pi.youtrackProject }),
      );
      onDone();
    } catch (err) {
      if (isApiError(err, "short_name_taken")) show({ shortName: t("integrations.shortNameTaken") });
      else if (isApiError(err, "youtrack_project_unknown")) show({ shortName: t("integrations.youtrackUnknown", { shortName: shortName.trim().toUpperCase() }) });
      else if (isApiError(err, "youtrack_projects_pending")) show({ shortName: t("integrations.youtrackStillReading") });
      else if (isApiError(err, "validation") && err.field === "shortName") show({ shortName: fieldError(t, err.detail, "shortName") });
      else setFormError(errorMessage(t, err));
    }
  }

  const choose = (name: string) => {
    setShortName(name);
    clear("shortName");
  };
  const choices: Choice[] = (data?.projects ?? []).map((p) => {
    const other = p.linkedTo && p.linkedTo.id !== project.id ? p.linkedTo.name : undefined;
    return {
      id: p.shortName,
      title: p.name,
      disabled: !!other,
      note: [p.shortName, other && t("integrations.youtrackTakenBy", { project: other }), p.archived && t("integrations.youtrackArchived")].filter(Boolean).join(" · "),
    };
  });
  // The chosen one stays in view when the search hides it, or when YouTrack does not have it (any more).
  if (shortName && !choices.some((c) => c.id === shortName)) choices.unshift({ id: shortName, title: shortName });
  if (current) choices.unshift({ id: NONE, title: t("integrations.youtrackUnlink") });

  return (
    <FormDialog
      title={t("integrations.youtrackLinkForm")}
      saveLabel={t("integrations.saveYoutrackProject")}
      dirty={shortName.trim() !== current || who !== access}
      saving={bind.isPending}
      error={formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      {!current && <p className="muted">{t("integrations.youtrackLinkHint")}</p>}
      {/* Before the project, not under the list: it must be read before the issues are opened to anybody. */}
      <RadioGroup legend={t("integrations.boardAccess")} hint={t("integrations.boardAccessHint")} name="board-access" value={who} onValueChange={setWho}>
        {(["members", "owner"] as const).map((a) => (
          <Radio key={a} value={a}>
            {t(`integrations.boardAccess_${a}`)}
          </Radio>
        ))}
      </RadioGroup>
      {unconnected && <p className="muted">{t("integrations.youtrackNotConnected")}</p>}
      {!unconnected && (
        <div className="row choice-state">
          <div className="muted">
            <output aria-busy={reading}>{reading && t("integrations.youtrackReading")}</output>
            {!reading && data?.readAt && <>{t("integrations.youtrackReadAt")} <RelativeTime iso={data.readAt} /></>}
          </div>
          <Button size="sm" disabled={reading} onClick={() => refresh.mutate()}>
            {t("integrations.youtrackRefresh")}
          </Button>
        </div>
      )}
      {!unconnected && <FormAlert message={!reading && data?.check.status === "failed" ? youtrackCheckFailure(t, data.check) : failed ? errorMessage(t, list.error) : undefined} />}
      <NotApplied q={list} />
      {list.isPending && <Loading />}
      {byHand ? (
        <TextField
          ref={register("shortName")}
          label={t("integrations.youtrackShortName")}
          hint={t(current ? "integrations.youtrackProjectHintUnlink" : "integrations.youtrackProjectHint")}
          error={errors.shortName}
          autoCapitalize="characters"
          autoComplete="off"
          spellCheck={false}
          value={shortName}
          onChange={(e) => choose(e.target.value)}
        />
      ) : (
        data?.readAt && (
          <>
            {(query !== "" || data.total > SEARCH_FROM) && (
              // `form` of nothing: Enter searches, it does not save the form around the field.
              <FilterText type="search" form="none" label={t("integrations.youtrackSearch")} value={query} onChange={setQuery} />
            )}
            <ChoiceList
              ref={register("shortName")}
              kind="radio"
              label={t("integrations.youtrackProject")}
              choices={choices}
              selected={[shortName]}
              error={errors.shortName}
              onChange={choose}
            />
            {data.total === 0 && !list.notApplied && <p className="muted">{query ? t("integrations.youtrackNoMatch", { query }) : t("integrations.youtrackNone")}</p>}
            {data.total > data.projects.length && <p className="muted">{t("integrations.youtrackMore", { shown: data.projects.length, total: data.total })}</p>}
            {data.truncated && <p className="muted">{t("integrations.youtrackTruncated")}</p>}
          </>
        )
      )}
      {!failed && data?.readAt && (
        <Button variant="ghost" size="sm" className="choice-other" onClick={() => {
            choose(shortName.trim().toUpperCase()); // as the list has it
            setTyping(!typing);
          }}>
          {t(typing ? "integrations.youtrackFromList" : "integrations.youtrackByHand")}
        </Button>
      )}
    </FormDialog>
  );
}
