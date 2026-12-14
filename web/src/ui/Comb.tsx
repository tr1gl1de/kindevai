/**
 * The middles of the cells from Kibi outwards, the order in which they light up: half a cell across, a row down. Neighbours
 * share their sides (x + y is even), and none lies behind the title or the form.
 */
const CELLS = [
  [5, 1], [-5, 1], [-7, 1], [7, 1], [8, 2], [-9, 1], [-8, 2], [9, 3], [-10, 2], [10, 2], [-11, 3], [11, 1], [12, 2], [-12, 2],
  [-13, 1], [13, 3], [-14, 4], [14, 4], [15, 1], [-15, 3], [15, 5], [-17, 3], [17, 3], [-16, 4],
] as const;

/**
 * The comb behind Kibi on the first screens (KIN-341): it lights up cell by cell once, in a second, and then stands still, so
 * it costs nothing while someone types. Decorative only; with reduced motion it is there from the start.
 */
export const Comb = () => (
  <div className="comb" aria-hidden="true">
    <svg viewBox="-600 0 1200 330" preserveAspectRatio="xMidYMin slice" focusable="false">
      {CELLS.map(([x, y], i) => (
        <path key={`${x} ${y}`} style={{ animationDelay: `calc(var(--motion-fast) * ${i / 2})` }} d={`M${x * 26} ${y * 45}m0-27 23 13v27l-23 13-23-13v-27Z`} />
      ))}
    </svg>
  </div>
);
