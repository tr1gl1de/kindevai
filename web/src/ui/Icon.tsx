/** A shape of the icon set: its SVG elements with their attributes. */
export type IconNode = (readonly [tag: "circle" | "ellipse" | "line" | "path" | "polygon" | "polyline" | "rect", attributes: Readonly<Record<string, string | number>>])[];

export type IconSize = 14 | 16 | 20 | 24 | 32;

/** Every line is this thick at every size, about as heavy as the text beside it (Apple HIG, Icons). */
const LINE_PX = 1.5;

/**
 * The one icon (KIN-270): a shape of ui/icons.ts in the text colour, always decorative: the control or the text beside it
 * carries the name. Its lines are drawn for `size` in px: a class that sizes it too keeps to that size.
 */
export function Icon({ of, size = 20, className, tone }: {
  of: IconNode;
  size?: IconSize;
  className?: string;
  /** For the stylesheet: the colour of a state (ui/Badge). */
  tone?: string;
}) {
  return (
    <svg className={className} data-tone={tone} width={size} height={size} aria-hidden="true" focusable="false" viewBox="0 0 24 24"
      fill="none" stroke="currentColor" strokeWidth={(LINE_PX * 24) / size} strokeLinecap="round" strokeLinejoin="round">
      {of.map(([Shape, attributes], i) => <Shape key={i} {...attributes} />)}
    </svg>
  );
}
