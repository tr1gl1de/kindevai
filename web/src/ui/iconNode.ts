/** A shape of the icon set: its SVG elements with their attributes. */
export type IconNode = (readonly [tag: "circle" | "ellipse" | "line" | "path" | "polygon" | "polyline" | "rect", attributes: Readonly<Record<string, string | number>>])[];
