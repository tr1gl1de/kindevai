import { useTranslation } from "react-i18next";
import { Button } from "../ui/Button";
import { Dialog } from "../ui/Dialog";
import { NavGroup, NavItem } from "./NavLinks";
import { navSections, type NavPage } from "./navigation";
import { SetupReminder } from "./SetupReminder";

/** What the tab bar has no room for, in the menu's own groups. A page or Escape closes it. */
export function MoreSheet({ owner, shown, current, onClose }: {
  owner: boolean;
  /** The pages with a tab of their own. */
  shown: readonly NavPage[];
  current: NavPage | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  return (
    <Dialog title={t("nav.more")} size="sm" onClose={onClose} footer={<Button onClick={onClose}>{t("nav.close")}</Button>}>
      <div className="nav-sheet">
        {owner && <SetupReminder onClick={onClose} />}
        {navSections(owner).map(({ label, pages }) => (
          <NavGroup key={label} label={t(label)}>
            {pages
              .filter((page) => !shown.includes(page))
              .map((page) => (
                <NavItem key={page} page={page} current={page === current} onClick={onClose} />
              ))}
          </NavGroup>
        ))}
      </div>
    </Dialog>
  );
}
