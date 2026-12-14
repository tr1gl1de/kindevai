import { useId } from "react";
import { useTranslation } from "react-i18next";
import type { Schedule, ScheduleWindow, Weekday } from "../../api/types";
import { Button } from "../../ui/Button";
import { TextField } from "../../ui/Field";
import { crossesMidnight, MAX_WINDOWS, newWindow, sortDays, timezones, WEEKDAYS, type ScheduleIssue } from "./schedule";

/**
 * KIN-220: a weekly schedule (KIN-216) — IANA timezone and up to 7 windows of weekdays and times; a stop before the
 * start runs past midnight. Errors are shown next to the window they belong to; the caller lists them in its summary.
 */
export function ScheduleEditor({
  value,
  onChange,
  issues,
  showErrors,
}: {
  value: Schedule;
  onChange: (s: Schedule) => void;
  issues: ScheduleIssue[];
  /** Validate on submit, then live (ux.md): errors appear once the Owner tried to save. */
  showErrors: boolean;
}) {
  const { t } = useTranslation();
  const listId = useId();
  const zones = timezones();
  const tzError = showErrors && issues.some((i) => i.code === "timezone") ? t("ghSchedule.err_timezone") : undefined;
  const setWindow = (i: number, w: ScheduleWindow) => onChange({ ...value, windows: value.windows.map((x, j) => (j === i ? w : x)) });
  return (
    <div className="gh-schedule">
      <TextField
        label={t("ghSchedule.timezone")}
        hint={t("ghSchedule.timezoneHint")}
        error={tzError}
        value={value.timezone}
        list={zones.length ? listId : undefined}
        autoComplete="off"
        spellCheck={false}
        onChange={(e) => onChange({ ...value, timezone: e.target.value })}
        onBlur={(e) => onChange({ ...value, timezone: e.target.value.trim() })}
      />
      {zones.length > 0 && (
        <datalist id={listId}>
          {zones.map((z) => (
            <option key={z} value={z}>
              {z}
            </option>
          ))}
        </datalist>
      )}
      {value.windows.length === 0 && <p className="muted">{t("ghSchedule.noWindows")}</p>}
      <ol className="gh-windows">
        {value.windows.map((w, i) => (
          <WindowRow
            key={i}
            index={i}
            w={w}
            issue={showErrors ? issues.find((x) => x.window === i) : undefined}
            onChange={(next) => setWindow(i, next)}
            onRemove={() => onChange({ ...value, windows: value.windows.filter((_, j) => j !== i) })}
          />
        ))}
      </ol>
      <Button size="sm" disabled={value.windows.length >= MAX_WINDOWS} onClick={() => onChange({ ...value, windows: [...value.windows, newWindow()] })}>
        {t("ghSchedule.addWindow")}
      </Button>
      {value.windows.length >= MAX_WINDOWS && <p className="muted small">{t("ghSchedule.maxWindows", { count: MAX_WINDOWS })}</p>}
    </div>
  );
}

function WindowRow({
  index,
  w,
  issue,
  onChange,
  onRemove,
}: {
  index: number;
  w: ScheduleWindow;
  issue?: ScheduleIssue;
  onChange: (w: ScheduleWindow) => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  const errId = useId();
  const n = index + 1;
  const toggle = (d: Weekday) => onChange({ ...w, days: w.days.includes(d) ? w.days.filter((x) => x !== d) : sortDays([...w.days, d]) });
  const timeError = issue && issue.code !== "days" ? t(`ghSchedule.err_${issue.code}`) : undefined;
  return (
    <li className="gh-window">
      <fieldset aria-describedby={issue?.code === "days" ? errId : undefined}>
        <legend>{t("ghSchedule.window", { n })}</legend>
        <fieldset className="gh-days">
          <legend className="visually-hidden">{t("ghSchedule.daysLabel", { n })}</legend>
          {WEEKDAYS.map((d) => (
            <label key={d} className="gh-day">
              <input type="checkbox" checked={w.days.includes(d)} onChange={() => toggle(d)} />
              <span>{t(`ghSchedule.day_${d}`)}</span>
            </label>
          ))}
        </fieldset>
        <div className="gh-times">
          <TextField
            type="time"
            measure="short"
            label={t("ghSchedule.start")}
            value={w.start}
            error={timeError}
            onChange={(e) => onChange({ ...w, start: e.target.value })}
          />
          <TextField type="time" measure="short" label={t("ghSchedule.stop")} value={w.stop} onChange={(e) => onChange({ ...w, stop: e.target.value })} />
          <Button size="sm" variant="ghost" onClick={onRemove}>
            {t("ghSchedule.removeWindow", { n })}
          </Button>
        </div>
        {issue?.code === "days" && (
          <p id={errId} className="field-error">
            {t("ghSchedule.err_days")}
          </p>
        )}
        {crossesMidnight(w) && <p className="muted small">{t("ghSchedule.crossesMidnight", { start: w.start, stop: w.stop })}</p>}
      </fieldset>
    </li>
  );
}

/** What a schedule means for the runners (KIN-216), shown under every schedule editor. */
export function ScheduleNotes() {
  const { t } = useTranslation();
  return (
    <ul className="gh-notes muted small">
      <li>{t("ghSchedule.noteWaits")}</li>
      <li>{t("ghSchedule.noteManual")}</li>
      <li>{t("ghSchedule.noteNoAlert")}</li>
      <li>{t("ghSchedule.noteDst")}</li>
    </ul>
  );
}
