import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { Chip } from "./Chip";
import { warningIcon } from "./icons";

/** So many chips are shown before the rest folds; one more than this is shown whole (a "show 1 more" saves nothing). */
const SHOWN = 3;

/**
 * A list of chips that folds after the first few (KIN-406: a step's files, owner 15.12.2026: names only folded, with
 * their count). The button says how many there are and opens the rest in place. `missing`: the items that are not there
 * (a tool no machine has), each shown as `missingLabel` says, with the warning icon.
 */
export function PathChips({ items, label, missing, missingLabel }: {
  items: string[];
  label: string;
  missing?: ReadonlySet<string>;
  missingLabel?: (item: string) => string;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  if (items.length === 0) return null;
  const folds = items.length > SHOWN + 1;
  const shown = folds && !open ? items.slice(0, SHOWN) : items;
  return (
    <div className="row chips">
      <ul className="tags chips-list" aria-label={label}>
        {shown.map((x, i) => (
          // The agent may name one path twice: the position keeps the keys apart.
          <li key={`${i}:${x}`}>
            {missing?.has(x) ? (
              <Chip code icon={warningIcon} missing>
                {missingLabel ? missingLabel(x) : x}
              </Chip>
            ) : (
              <Chip code>{x}</Chip>
            )}
          </li>
        ))}
      </ul>
      {folds && (
        <Button variant="ghost" size="sm" className="chips-more" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? t("ui.showFewer") : t("ui.showAllCount", { n: items.length })}
        </Button>
      )}
    </div>
  );
}
