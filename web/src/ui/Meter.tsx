/**
 * A ratio against a limit (dataviz "meter"): the native <meter>, so its value and level are exposed to assistive tech;
 * the fill is the accent below `low`, the warning colour from `low`, danger from `high` (brand tokens in styles.css), and the caller always prints the value in text too.
 * Shared by the Overview CLI limits tile (KIN-172) and the runner usage meters (KIN-143).
 */
export function Meter({ value, label, high = 90, low = 75, className }: {
  /** Percent used, 0–100. */
  value: number;
  /** The accessible name, including the value ("Claude: 42% used"). */
  label: string;
  /** Percent from which the fill shows the warning level. */
  low?: number;
  /** Percent from which the fill shows the high level. */
  high?: number;
  className?: string;
}) {
  const v = Math.min(100, Math.max(0, Math.round(value)));
  // <meter> counts a value equal to `high` as the middle region; KIN-142 calls "high" anything at or above it.
  return (
    <meter className={["meter", className].filter(Boolean).join(" ")} min={0} max={100} low={low} high={high - 0.5} optimum={0} value={v}
      aria-label={label} />
  );
}
