/** Something is going on (decorative: the text beside it, or the busy control, says what). "sm" fits a line of text. */
export const Spinner = ({ size }: { size?: "sm" }) => <span className={size ? "spinner spinner-sm" : "spinner"} aria-hidden="true" />;
