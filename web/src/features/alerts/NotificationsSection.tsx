import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { NotificationPreferences, NotificationType } from "../../api/types";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { FormFooter } from "../../ui/FormFooter";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { useProjects } from "../projects/api";
import { useNotificationPreferences, useSaveNotificationPreferences } from "./api";
import "./alerts.css";
import { Intro } from "../../ui/Intro";

const allTypes: NotificationType[] = ["approval_requested", "alert_raised", "task_finished", "task_pr_opened", "task_merged",
  "task_needs_input", "task_blocked", "artifact_returned"];

/** Account page: which Telegram notifications this user receives and in which language. */
export function NotificationsSection() {
  const { t } = useTranslation();
  const prefs = useNotificationPreferences();
  return (
    <>
      {prefs.isPending ? (
        <Loading />
      ) : prefs.isError ? (
        <ErrorState message={errorMessage(t, prefs.error)} onRetry={() => void prefs.refetch()} />
      ) : (
        <PreferencesForm initial={prefs.data} />
      )}
    </>
  );
}

function PreferencesForm({ initial }: { initial: NotificationPreferences }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveNotificationPreferences();
  // mutedProjects stays undefined until the user changes the list: an untouched form then leaves the stored list as
  // it is, so a project muted meanwhile (another tab, the project page) is not unmuted by saving a language change.
  const [draft, setDraft] = useState<NotificationPreferences>({ language: initial.language, disabled: initial.disabled });
  // What the server has: what the form opened with, then what was last saved.
  const [saved, setSaved] = useState(draft);
  const [error, setError] = useState<string>();
  // Known types only: a type a newer server adds has no label here yet.
  const types = (initial.types ?? allTypes).filter((x) => allTypes.includes(x));
  // Muted projects stay listed until saved, so unticking one by mistake can be undone before saving.
  const [listed] = useState(initial.mutedProjects ?? []);

  function toggle(type: NotificationType, on: boolean) {
    setDraft((d) => ({ ...d, disabled: on ? d.disabled.filter((x) => x !== type) : [...d.disabled, type] }));
  }

  function mute(id: string, on: boolean) {
    setDraft((d) => {
      const rest = (d.mutedProjects ?? listed).filter((x) => x !== id);
      return { ...d, mutedProjects: on ? [...rest, id] : rest };
    });
  }

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setError(undefined);
    try {
      await save.mutateAsync(draft);
      setSaved(draft);
      notify(t("notifications.saved"));
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  const sameSet = (a: string[], b: string[]) => a.length === b.length && a.every((x) => b.includes(x));
  const dirty =
    draft.language !== saved.language || !sameSet(draft.disabled, saved.disabled) || !sameSet(draft.mutedProjects ?? listed, saved.mutedProjects ?? listed);

  return (
    <>
      {initial.telegramLinked ? (
        <Intro text={t("notifications.intro")} more={t("notifications.introMore")} />
      ) : (
        <p className="muted">
          {t("notifications.notLinked")} <Link to="/account/security">{t("notifications.link")}</Link>
        </p>
      )}
      <form onSubmit={(ev) => void onSubmit(ev)} noValidate>
        <FormAlert message={error} />
        <fieldset className="checkbox-list">
          <legend>{t("notifications.typesLegend")}</legend>
          {types.map((type) => (
            <div key={type} className="checkbox-item">
              <input
                type="checkbox"
                id={`notify-${type}`}
                aria-describedby={`notify-${type}-hint`}
                checked={!draft.disabled.includes(type)}
                onChange={(e) => toggle(type, e.target.checked)}
              />
              <label htmlFor={`notify-${type}`}>{t(`notifications.type_${type}`)}</label>
              <p id={`notify-${type}-hint`} className="field-hint">
                {t(`notifications.hint_${type}`)}
              </p>
            </div>
          ))}
        </fieldset>
        <MutedProjects listed={listed} muted={draft.mutedProjects ?? listed} onChange={mute} />
        <div className="field">
          <label htmlFor="notifications-language">{t("notifications.language")}</label>
          <select
            id="notifications-language"
            value={draft.language}
            onChange={(e) => setDraft({ ...draft, language: e.target.value === "ru" ? "ru" : "en" })}
          >
            <option value="en">English</option>
            <option value="ru">Русский</option>
          </select>
        </div>
        <FormFooter dirty={dirty} saving={save.isPending} label={t("notifications.save")} />
      </form>
    </>
  );
}

/** The projects this user muted (KIN-145): untick to hear from one again; muting happens on the project page. */
function MutedProjects({ listed, muted, onChange }: { listed: string[]; muted: string[]; onChange: (id: string, on: boolean) => void }) {
  const { t } = useTranslation();
  const projects = useProjects();
  // A project the user has left is shown by its id; while the names load, an ellipsis instead of an opaque id.
  const name = (id: string) => (projects.data ? (projects.data.find((p) => p.id === id)?.name ?? id) : "…");
  return (
    <fieldset className="checkbox-list" aria-describedby="muted-projects-hint">
      <legend>{t("notifications.mutedLegend")}</legend>
      <p id="muted-projects-hint" className="field-hint">
        {listed.length === 0 ? t("notifications.mutedNone") : t("notifications.mutedHint")}
      </p>
      {listed.map((id) => (
        <label key={id} className="checkbox-item">
          <input type="checkbox" checked={muted.includes(id)} onChange={(e) => onChange(id, e.target.checked)} /> {name(id)}
        </label>
      ))}
    </fieldset>
  );
}
