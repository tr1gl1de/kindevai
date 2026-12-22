import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../../api/client";
import type { ColumnCategory, TrackerSettings } from "../../../api/types";
import { Button } from "../../../ui/Button";
import { Disclosure } from "../../../ui/Disclosure";
import { errorMessage } from "../../../ui/errors";
import { FormAlert } from "../../../ui/feedback";
import { SelectField, TextField } from "../../../ui/Field";
import { FieldGroup } from "../../../ui/FieldGroup";
import { FormFooter } from "../../../ui/FormFooter";
import { useNotify } from "../../../ui/notify";
import { useSaveTrackerSettings, useStoreTrackerSettings, useTrackerSettings } from "./api";
import { ColumnsEditor, type ColumnErrors } from "./ColumnsEditor";
import { CATEGORIES, columnName, TASK_STATES, toDraft, toRequest, validKey, validName, validWip, type Draft } from "./model";
import { stateTarget } from "./StateTarget";
import { useCategoryName } from "./useCategoryName";

interface Errors {
  key?: string;
  columns?: string;
  column: Record<string, ColumnErrors>;
}
const NO_ERRORS: Errors = { column: {} };

/**
 * The board's key, columns, auto-run column and state map: one form, because the server replaces them together under
 * one settings token. A draft survives background refreshes; settings changed by someone else are never overwritten.
 */
export function BoardSettingsForm({ projectId, settings, onDirty }: {
  projectId: string;
  settings: TrackerSettings;
  onDirty: (dirty: boolean) => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const categoryName = useCategoryName();
  const save = useSaveTrackerSettings(projectId);
  const store = useStoreTrackerSettings(projectId);
  const current = useTrackerSettings(projectId);
  const form = useRef<HTMLFormElement>(null);
  const titleId = useId();
  const [base, setBase] = useState(settings);
  const [draft, setDraft] = useState(() => toDraft(settings));
  const [errors, setErrors] = useState<Errors>(NO_ERRORS);
  const [formError, setFormError] = useState<string>();
  const [failed, setFailed] = useState(0); // counts refused submits: focus goes to the first error

  // The first card fixes the key without changing the settings token: an edited key is dropped then, not sent.
  const locked = settings.keyLocked;
  const request = () => toRequest(base, locked ? { ...draft, key: settings.key } : draft, categoryName);
  const dirty = JSON.stringify(request()) !== JSON.stringify(toRequest(base, toDraft(base), categoryName));
  const changedElsewhere = settings.version !== base.version;
  if (changedElsewhere && !dirty) {
    setBase(settings);
    setDraft(toDraft(settings));
  }
  const conflict = changedElsewhere && dirty && !save.isPending;

  useEffect(() => {
    onDirty(dirty);
    return () => onDirty(false);
  }, [dirty, onDirty]);
  useEffect(() => {
    if (failed > 0) form.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus();
  }, [failed]);

  const load = (s: TrackerSettings) => {
    setBase(s);
    setDraft(toDraft(s));
    setErrors(NO_ERRORS);
    setFormError(undefined);
  };
  const change = (patch: Partial<Draft>) => setDraft((d) => ({ ...d, ...patch }));
  const refuse = (e: Partial<Errors>) => {
    setErrors({ ...NO_ERRORS, ...e });
    setFailed((n) => n + 1);
  };

  function check(): boolean {
    const e: Errors = { column: {} };
    if (!locked && !validKey(draft.key)) e.key = t("trackerSettings.keyFormat");
    for (const c of draft.columns) {
      const ce: ColumnErrors = {};
      if (!validName(columnName(c, categoryName))) ce.name = t("trackerSettings.nameError");
      if (!validWip(c.wip)) ce.wip = t("trackerSettings.wipError");
      if (ce.name || ce.wip) e.column[c.uid] = ce;
    }
    if (!draft.columns.some((c) => c.category === "done")) e.columns = t("trackerSettings.doneRequired");
    if (!e.key && !e.columns && Object.keys(e.column).length === 0) return true;
    refuse(e);
    return false;
  }

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    setErrors(NO_ERRORS);
    if (!check()) return;
    try {
      const next = await save.mutateAsync(request());
      load(next);
      store(next);
      notify(t("trackerSettings.saved"));
    } catch (err) {
      if (isApiError(err, "key_taken")) refuse({ key: t("trackerSettings.keyTaken") });
      else if (isApiError(err, "validation") && err.field === "key") refuse({ key: t("trackerSettings.keyFormat") });
      else if (isApiError(err, "validation") && err.detail === "column_unknown") refuse({ columns: t("trackerSettings.unknownColumn") });
      else if (isApiError(err, "conflict")) await current.refetch(); // the newer settings raise the conflict notice
      else if (isApiError(err, "column_not_empty")) {
        void current.refetch(); // the card counts
        refuse({ columns: t("trackerSettings.notEmpty") });
      } else if (isApiError(err, "key_locked")) {
        void current.refetch();
        setFormError(t("trackerSettings.keyLocked"));
      } else setFormError(errorMessage(t, err));
    }
  }

  const named = draft.columns.map((c) => ({ category: c.category, name: columnName(c, categoryName) }));
  const saved = draft.columns.filter((c) => c.id);

  const wrong = !!formError || !!errors.key || !!errors.columns || Object.keys(errors.column).length > 0;

  return (
    // Folded (KIN-589): it is set once and is long. It opens by itself for unsaved changes and errors, and its row names them.
    <Disclosure
      variant="section"
      className="card tracker-board"
      title={t("trackerSettings.boardTitle")}
      titleId={titleId}
      headingLevel={3}
      reveal={dirty || wrong}
      meta={
        dirty
          ? t("trackerSettings.boardUnsaved")
          : t("trackerSettings.boardSummary", { columns: t("trackerSettings.columnsCount", { count: draft.columns.length }), key: locked ? settings.key : draft.key })
      }
    >
      <form ref={form} noValidate onSubmit={(e) => void onSubmit(e)} aria-labelledby={titleId} className="form-card tracker-form">
        <FormAlert message={formError} />
        {conflict && (
          <div className="tracker-conflict">
            <FormAlert message={t("trackerSettings.conflict")} />
            <Button onClick={() => load(settings)}>{t("trackerSettings.reload")}</Button>
          </div>
        )}
        <TextField
          label={t("trackerSettings.key")}
          measure="short"
          hint={locked ? t("trackerSettings.keyLocked") : t("trackerSettings.keyHint", { key: draft.key || "WEB" })}
          error={errors.key}
          disabled={locked}
          maxLength={10}
          autoComplete="off"
          autoCapitalize="characters"
          spellCheck={false}
          // Once locked, the stored key: a draft from before the first card cannot be saved.
          value={locked ? settings.key : draft.key}
          onChange={(e) => {
            change({ key: e.target.value.toUpperCase() });
            setErrors((x) => ({ ...x, key: undefined }));
          }}
        />
        <ColumnsEditor
          columns={draft.columns}
          counts={Object.fromEntries(settings.columns.map((c) => [c.id, c.count]))}
          errors={errors.column}
          error={errors.columns}
          onChange={(columns) => {
            // The auto-run column goes with its column.
            change({ columns, autoRun: columns.some((c) => c.id === draft.autoRun) ? draft.autoRun : "" });
            setErrors((x) => ({ ...x, columns: undefined }));
          }}
          onFixed={(uid) =>
            setErrors((x) => {
              const column = { ...x.column };
              delete column[uid];
              return { ...x, column };
            })
          }
        />
        <SelectField
          label={t("trackerSettings.autoRun")}
          hint={
            saved.length < draft.columns.length
              ? `${t("trackerSettings.autoRunHint")} ${t("trackerSettings.autoRunNew")}`
              : t("trackerSettings.autoRunHint")
          }
          value={draft.autoRun}
          onChange={(e) => change({ autoRun: e.target.value })}
        >
          <option value="">{t("trackerSettings.autoRunOff")}</option>
          {saved.map((c) => (
            <option key={c.uid} value={c.id}>
              {columnName(c, categoryName) || t("trackerSettings.unnamed")}
            </option>
          ))}
        </SelectField>
        <FieldGroup legend={t("trackerSettings.statesTitle")} hint={t("trackerSettings.statesHint")}>
          <div className="tracker-states">
            {TASK_STATES.map((st) => (
              <SelectField
                key={st}
                label={t(`tasks.state_${st}`)}
                value={draft.states[st] ?? ""}
                onChange={(e) => change({ states: { ...draft.states, [st]: e.target.value as ColumnCategory | "" } })}
              >
                {/* Only a state without a default category can leave the card in place. */}
                {!base.defaultStateMap[st] && <option value="">{t("trackerSettings.stateLeave")}</option>}
                {CATEGORIES.map((c) => (
                  <option key={c} value={c}>
                    {stateTarget(t, c, named)}
                  </option>
                ))}
              </SelectField>
            ))}
          </div>
        </FieldGroup>
        <FormFooter dirty={dirty} saving={save.isPending} label={t("trackerSettings.save")} sticky={dirty}>
          {dirty && !conflict && (
            <Button variant="ghost" onClick={() => load(settings)} disabled={save.isPending}>
              {t("trackerSettings.discard")}
            </Button>
          )}
        </FormFooter>
      </form>
    </Disclosure>
  );
}
