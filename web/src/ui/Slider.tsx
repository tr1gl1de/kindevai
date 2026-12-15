import { useId, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { undoIcon } from "./icons";
import { Icon } from "./Icon";
import { Input } from "./Input";
import { numberFormat } from "./intl";
import { Segmented } from "./Segmented";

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
 * from `defaultValue`; after it the focus stays on the range, as the button goes away.
 * Sources: APG slider pattern (https://www.w3.org/WAI/ARIA/apg/patterns/slider/), WCAG 4.1.3 for the status, GOV.UK
 * text input (label above, hint under), HIG 44 pt targets.
 */
export function Slider({ label, unit, min, max, step = 1, value, defaultValue, onChange, valueText, marker, presets, hint, disabled }: {
  label: string;
  /** Short unit after the figure, from `ui.units.*` (callers translate it). */
  unit?: string;
  min: number;
  max: number;
  step?: number;
  value: number;
  /** The value "Reset" brings back; no reset without it. */
  defaultValue?: number;
  onChange: (value: number) => void;
  /** How a value reads, unit included (aria-valuetext, the preview, the marker, reset); default: the number and the unit. */
  valueText?: (value: number) => string;
  /** The current use, drawn as a tick on the track and said in words under it. */
  marker?: { value: number; label: string };
  presets?: readonly { value: number; label: string }[];
  hint?: string;
  disabled?: boolean;
}) {
  const { t, i18n } = useTranslation();
  const id = useId();
  const rangeRef = useRef<HTMLInputElement>(null);
  const [draft, setDraft] = useState<string | null>(null);
  const [said, setSaid] = useState("");
  const fmt = (n: number) => numberFormat(i18n.language).format(n);
  /** A figure as the number field takes it, with the unit. */
  const raw = (n: number) => (unit ? `${fmt(n)} ${unit}` : fmt(n));
  const text = valueText ?? raw;
  const shown = snap(value, min, max, step);
  const send = (n: number) => {
    if (n !== value) onChange(n);
  };
  /** The range or a preset moved: what was typed gives way. */
  const slide = (n: number) => {
    setDraft(null);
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
    slide(move(shown));
  };
  const typed = (entry: string) => {
    setDraft(entry);
    const n = entry.trim() === "" ? Number.NaN : Number(entry);
    if (valid(n, min, max, step)) send(n);
  };
  const commit = () => {
    if (draft === null) return;
    setDraft(null);
    const n = draft.trim() === "" ? Number.NaN : Number(draft);
    if (!Number.isFinite(n) || valid(n, min, max, step)) return; // empty: the value stays; valid: already sent
    const near = snap(n, min, max, step);
    send(near);
    setSaid(t("ui.slider.clamped", { name: label, value: text(near) }));
  };
  const reset = () => {
    if (defaultValue === undefined) return;
    send(defaultValue);
    setDraft(null);
    setSaid(t("ui.slider.wasReset", { name: label, value: text(defaultValue) }));
    rangeRef.current?.focus();
  };
  // The share of the scale; the thumb's centre travels a thumb's width less than the track.
  const share = (n: number) => (Math.min(max, Math.max(min, n)) - min) / (max - min || 1);
  const scale = t(step === 1 ? "ui.slider.range" : "ui.slider.rangeStep", { min: fmt(min), max: raw(max), step: fmt(step) });
  const changed = defaultValue !== undefined && shown !== defaultValue;
  return (
    <div className="slider">
      <div className="slider-head">
        <label htmlFor={`${id}-range`} className="slider-label">
          {label}
        </label>
        <span className="slider-value" aria-hidden="true">
          {text(shown)}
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
            aria-describedby={[marker && `${id}-marker`, hint && `${id}-hint`].filter(Boolean).join(" ") || undefined}
            onKeyDown={onKey}
            onChange={(e) => slide(Number(e.target.value))}
          />
          {marker && <span className="slider-marker" style={{ left: `calc(${share(marker.value)} * (100% - var(--slider-thumb)) + var(--slider-thumb) / 2)` }} aria-hidden="true" />}
          <div className="slider-ends" aria-hidden="true">
            <span>{text(min)}</span>
            <span>{text(max)}</span>
          </div>
        </div>
        <Input
          className="slider-number"
          type="number"
          inputMode="decimal"
          min={min}
          max={max}
          step={step}
          disabled={disabled}
          aria-label={t("ui.slider.exact", { name: label })}
          aria-describedby={`${id}-scale`}
          value={draft ?? String(shown)}
          onChange={(e) => typed(e.target.value)}
          onBlur={commit}
          onKeyDown={(e) => {
            // A form is submitted by Enter only with a value that was sent; one to be moved first stays here.
            if (e.key === "Enter" && draft !== null && !valid(Number(draft), min, max, step)) {
              e.preventDefault();
              commit();
            }
          }}
        />
        {unit && (
          <span className="slider-unit" aria-hidden="true">
            {unit}
          </span>
        )}
        <span id={`${id}-scale`} className="visually-hidden">
          {scale}
        </span>
      </div>
      {marker && (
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
          dotless
          options={presets.map((p) => ({ ...p, disabled }))}
          value={shown}
          onChange={slide}
        />
      )}
      {changed && !disabled && (
        <div>
          <Button size="sm" variant="ghost" icon={<Icon of={undoIcon} />} aria-label={t("ui.slider.resetNamed", { name: label, value: text(defaultValue) })} onClick={reset}>
            {t("ui.slider.reset", { value: text(defaultValue) })}
          </Button>
        </div>
      )}
      <output aria-live="polite" className="visually-hidden">
        {said}
      </output>
    </div>
  );
}
