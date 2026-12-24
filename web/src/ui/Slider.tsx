import { useEffect, useId, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { undoIcon } from "./icons";
import { Icon } from "./Icon";
import { Input } from "./Input";
import { numberFormat } from "./intl";
import { Segmented } from "./Segmented";
import { Spinner } from "./Spinner";
import { unitText, type Unit } from "./unit";
import { FieldError } from "./FieldError";

/** The nearest value from min to max that lies on a step counted from min. */
export function snap(n: number, min: number, max: number, step: number): number {
  const clamped = Math.min(max, Math.max(min, n));
  const steps = Math.round((clamped - min) / step);
  // A step that does not divide max - min: the last step that fits.
  const snapped = Math.min(max, min + steps * step);
  return snapped < min ? min : Number(snapped.toFixed(10));
}

const valid = (n: number, min: number, max: number, step: number) => Number.isFinite(n) && n >= min && n <= max && snap(n, min, max, step) === n;

/**
 * A limit setting (KIN-407): a native range with a number twin, the value with its unit beside the label, the ends of the
 * scale under the track, an optional marker of the current use and an optional block of presets (ui/Segmented).
 * min, max and step come from the caller, who takes them from the backend's limits; nothing outside them is ever sent:
 * a typed value that is out of range or between steps is held back while typing and moved to the nearest allowed value
 * when the field is left (Enter or Tab), which a polite status says. The keyboard follows the APG slider: arrows by a
 * step, PageUp/PageDown by a tenth of the scale, Home/End to the ends. "Reset to …" shows only while the value differs
 * from `defaultValue`; after it the focus stays on the range, as the button goes away. `onChange` follows every move (the
 * preview); `onCommit` fires once at the end of a gesture (key-up, pointer-up, leaving or Enter in the number field,
 * reset, preset), so a caller that saves at once saves once. Bounds that make no scale (max ≤ min) show the control
 * disabled; a step ≤ 0 is 1 and a value that is not a number is min, so no NaN reaches the page.
 * Sources: APG slider pattern (https://www.w3.org/WAI/ARIA/apg/patterns/slider/), WCAG 4.1.3 for the status, GOV.UK
 * text input (label above, hint under), HIG 44 pt targets.
 */
export function Slider({ label, unit, min: rawMin, max: rawMax, step: rawStep = 1, value: rawValue, defaultValue, onChange, onCommit, valueText, zero, marker, presets, hint, error, pending, disabled: rawDisabled }: {
  label: string;
  /** Short unit after the figure, from `ui.units.*` (callers translate it); a function of the figure for plural forms. */
  unit?: Unit;
  min: number;
  max: number;
  step?: number;
  value: number;
  /** The value "Reset" brings back (snapped onto the scale); no reset without it. */
  defaultValue?: number;
  /** Every move, for the preview. */
  onChange: (value: number) => void;
  /** Once at the end of a gesture: save here. */
  onCommit?: (value: number) => void;
  /** How a value reads, unit included (aria-valuetext, the preview, the marker, reset); default: the number and the unit. */
  valueText?: (value: number) => string;
  /**
   * The words for 0 where it means "none" (no limit): the number field stands empty with them as its placeholder, and
   * clearing it is the same as typing 0. They stand there alone, not beside the label or under the scale too.
   */
  zero?: string;
  /** The current use, drawn as a tick on the track and said in words under it. */
  marker?: { value: number; label: string };
  presets?: readonly { value: number; label: string }[];
  hint?: string;
  /** What went wrong with the value (a failed save), under the slider and on both controls. */
  error?: string;
  /** A save of the value is under way. */
  pending?: boolean;
  disabled?: boolean;
}) {
  const { t, i18n } = useTranslation();
  const id = useId();
  const rangeRef = useRef<HTMLInputElement>(null);
  // A number field with half a number ("1e") reads as empty: that is not a cleared field.
  const bad = useRef(false);
  const [draft, setDraft] = useState<string | null>(null);
  const [said, setSaid] = useState("");
  const frame = useRef(0);
  useEffect(() => () => cancelAnimationFrame(frame.current), []);
  // Bounds come from the backend: a scale that cannot be drawn is shown disabled, never as NaN.
  const min = Number.isFinite(rawMin) ? rawMin : 0;
  const broken = !(Number.isFinite(rawMax) && rawMax > min);
  const max = broken ? min : rawMax;
  const step = Number.isFinite(rawStep) && rawStep > 0 ? rawStep : 1;
  const disabled = rawDisabled || broken;
  const fmt = (n: number) => numberFormat(i18n.language).format(n);
  /** A figure as the number field takes it, with the unit. */
  const raw = (n: number) => (unit ? `${fmt(n)} ${unitText(unit, n)}` : fmt(n));
  const phrase = valueText ?? raw;
  const text = (n: number) => (zero !== undefined && n === 0 ? zero : phrase(n));
  const none = (n: number) => zero !== undefined && n === 0;
  const shown = snap(Number.isFinite(rawValue) ? rawValue : min, min, max, step);
  const reset = defaultValue === undefined || !Number.isFinite(defaultValue) ? undefined : snap(defaultValue, min, max, step);
  // The last value sent and the last one committed; a change from outside resets both.
  const latest = useRef(shown);
  const committed = useRef(shown);
  useEffect(() => {
    if (shown !== latest.current) latest.current = committed.current = shown;
  }, [shown]);
  /** Says a result once more even when the words are the same: the region is emptied first. */
  const announce = (words: string) => {
    setSaid("");
    cancelAnimationFrame(frame.current);
    frame.current = requestAnimationFrame(() => setSaid(words));
  };
  const quiet = () => {
    cancelAnimationFrame(frame.current);
    setSaid("");
  };
  const send = (n: number) => {
    latest.current = n;
    if (n !== shown || n !== rawValue) onChange(n);
  };
  const commitNow = () => {
    if (latest.current === committed.current) return;
    committed.current = latest.current;
    onCommit?.(latest.current);
  };
  /** The range or a preset moved: what was typed gives way. */
  const slide = (n: number) => {
    setDraft(null);
    quiet();
    send(snap(n, min, max, step));
  };
  const big = Math.max(step, snap(min + (max - min) / 10, min, max, step) - min);
  const keys: Record<string, (v: number) => number> = {
    ArrowRight: (v) => v + step,
    ArrowUp: (v) => v + step,
    ArrowLeft: (v) => v - step,
    ArrowDown: (v) => v - step,
    PageUp: (v) => v + big,
    PageDown: (v) => v - big,
    Home: () => min,
    End: () => max,
  };
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    const move = keys[e.key];
    if (!move) return;
    e.preventDefault();
    slide(move(latest.current));
  };
  const entered = (entry: string) => (entry.trim() === "" ? (zero !== undefined && !bad.current ? 0 : Number.NaN) : Number(entry));
  const typed = (entry: string, badInput: boolean) => {
    bad.current = badInput;
    setDraft(entry);
    quiet();
    const n = entered(entry);
    if (valid(n, min, max, step)) send(n);
  };
  /** Leaving the number field or Enter: an empty field gets the value back, an invalid one the nearest allowed value. */
  const settle = () => {
    if (draft !== null) {
      setDraft(null);
      const n = entered(draft);
      if (!Number.isFinite(n)) announce(t("ui.slider.kept", { name: label, value: text(latest.current) }));
      else if (!valid(n, min, max, step)) {
        const near = snap(n, min, max, step);
        send(near);
        announce(t("ui.slider.clamped", { name: label, value: text(near) }));
      } else if (none(n)) announce(t("ui.slider.marker", { label, value: text(n) }));
    }
    commitNow();
  };
  const toDefault = () => {
    if (reset === undefined) return;
    setDraft(null);
    send(reset);
    commitNow();
    announce(t("ui.slider.wasReset", { name: label, value: text(reset) }));
    rangeRef.current?.focus();
  };
  // The share of the scale; the thumb's centre travels a thumb's width less than the track.
  const share = (n: number) => (Number.isFinite(n) && max > min ? (Math.min(max, Math.max(min, n)) - min) / (max - min) : 0);
  const scale = t(step === 1 ? "ui.slider.range" : "ui.slider.rangeStep", { min: fmt(min), max: raw(max), step: fmt(step) });
  const changed = reset !== undefined && shown !== reset;
  const described = (...ids: (string | false | undefined)[]) => ids.filter(Boolean).join(" ") || undefined;
  return (
    <div className="slider" aria-busy={pending || undefined}>
      <div className="slider-head">
        <label htmlFor={`${id}-range`} className="slider-label">
          {label}
        </label>
        <span className="slider-value" aria-hidden="true">
          {pending && <Spinner size="sm" />}
          {!none(shown) && text(shown)}
        </span>
      </div>
      <div className="slider-row">
        <div className="slider-track">
          <Input
            ref={rangeRef}
            id={`${id}-range`}
            type="range"
            min={min}
            max={max}
            step={step}
            value={shown}
            disabled={disabled}
            aria-valuetext={text(shown)}
            style={{ "--slider-fill": `${share(shown) * 100}%` } as CSSProperties}
            aria-describedby={described(error && `${id}-error`, marker && `${id}-marker`, hint && `${id}-hint`, `${id}-scale`)}
            onKeyDown={onKey}
            onKeyUp={(e) => {
              if (e.key in keys) commitNow();
            }}
            onPointerUp={commitNow}
            onBlur={commitNow}
            onChange={(e) => slide(Number(e.target.value))}
          />
          {marker && Number.isFinite(marker.value) && (
            <span className="slider-marker" style={{ left: `calc(${share(marker.value)} * (100% - var(--slider-thumb)) + var(--slider-thumb) / 2)` }} aria-hidden="true" />
          )}
          <div className="slider-ends" aria-hidden="true">
            <span>{none(min) ? fmt(min) : text(min)}</span>
            <span>{text(max)}</span>
          </div>
        </div>
        <Input
          className={zero === undefined ? "slider-number" : "slider-number slider-number-words"}
          placeholder={zero}
          type="number"
          inputMode="decimal"
          min={min}
          max={max}
          step={step}
          disabled={disabled}
          invalid={!!error}
          aria-label={t("ui.slider.exact", { name: label })}
          aria-describedby={described(error && `${id}-error`, `${id}-scale`)}
          value={draft ?? (none(shown) ? "" : String(shown))}
          onChange={(e) => typed(e.target.value, e.target.validity.badInput)}
          onBlur={settle}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            // A form is submitted by Enter only with a value that was sent; one to be moved or restored first stays here.
            const pendingDraft = draft !== null && !valid(entered(draft), min, max, step);
            if (pendingDraft) e.preventDefault();
            settle();
          }}
        />
        {unit && (
          <span className="slider-unit" aria-hidden="true">
            {unitText(unit, shown)}
          </span>
        )}
        <span id={`${id}-scale`} className="visually-hidden">
          {scale}
        </span>
      </div>
      {error && (
        <FieldError id={`${id}-error`}>
          {error}
        </FieldError>
      )}
      {marker && Number.isFinite(marker.value) && (
        <p id={`${id}-marker`} className="field-hint">
          {t("ui.slider.marker", { label: marker.label, value: text(marker.value) })}
        </p>
      )}
      {hint && (
        <p id={`${id}-hint`} className="field-hint">
          {hint}
        </p>
      )}
      {presets && presets.length > 0 && (
        <Segmented
          label={t("ui.slider.presets", { name: label })}
          hideLegend
          options={presets.map((p) => ({ ...p, disabled }))}
          value={shown}
          onChange={(v) => {
            slide(v);
            commitNow();
          }}
        />
      )}
      {changed && !disabled && (
        <div>
          <Button size="sm" variant="ghost" icon={<Icon of={undoIcon} />} aria-label={none(reset) ? t("ui.slider.unlimitNamed", { name: label }) : t("ui.slider.resetNamed", { name: label, value: text(reset) })} onClick={toDefault}>
            {none(reset) ? t("ui.slider.unlimit") : t("ui.slider.reset", { value: text(reset) })}
          </Button>
        </div>
      )}
      <output aria-live="polite" className="visually-hidden">
        {said}
      </output>
    </div>
  );
}
