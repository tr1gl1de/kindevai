import { Icon } from "../../ui/Icon";

/** The passkey glyph (a person with a key): decorative, the button or row text names it. */
export function PasskeyIcon() {
  return (
    <Icon>
      <circle cx="9" cy="8" r="4" />
      <path d="M2 20c0-3.3 3.1-6 7-6 1.3 0 2.5.3 3.5.8M18 16.5V22m0-2.5h2" />
      <circle cx="18" cy="14" r="2.5" />
    </Icon>
  );
}
