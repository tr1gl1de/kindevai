import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";
import { isApiError } from "../api/client";
import type { Me } from "../api/types";
import { useLogout } from "../features/identity/api";
import { LanguageSwitcher } from "../i18n/LanguageSwitcher";
import { Avatar } from "../ui/Avatar";
import { BareButton } from "../ui/Button";
import { coreErrorMessage } from "../ui/coreErrors";
import { useNotify } from "../ui/notify";
import { Select } from "../ui/Input";
import { readTheme, saveTheme, THEMES, type ThemeChoice } from "../ui/theme";
import { NavIcon } from "./NavIcon";
import { shellChoice, otherShell, useWorkbenchFlag } from "../features/workbench/flag";
import { Icon } from "../ui/Icon";
import { openIcon, signOutIcon } from "../ui/icons";

/**
 * The header's user menu (KIN-157): a disclosure button (avatar initials and login) whose panel holds who is signed in,
 * the account page, the new view to try or leave (KIN-401), language, theme (not in Telegram, which sets its own) and sign-out. Escape closes it and returns
 * focus to the button; a press outside it and choosing a page close it.
 */
export function UserMenu({ me, themeChoice }: { me: Me; themeChoice: boolean }) {
  const { t } = useTranslation();
  const id = useId();
  const logout = useLogout();
  const notify = useNotify();
  // Open for the page it was opened on: any navigation closes it.
  const location = useLocation();
  const { pathname } = location;
  const [openOn, setOpenOn] = useState<string | null>(null);
  const open = openOn === pathname;
  const wrap = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const name = t("userMenu.named", { login: me.login });
  const ide = useWorkbenchFlag(); // KIN-401: the new view is a preview each person may try and leave

  useEffect(() => {
    if (!open) return;
    // Capture phase, so Escape closes this menu first and the navigation drawer behind it stays as it is.
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented || document.querySelector('[role="dialog"], [role="alertdialog"]')) return;
      e.preventDefault();
      setOpenOn(null);
      button.current?.focus();
    };
    const onPointer = (e: PointerEvent) => {
      if (!wrap.current?.contains(e.target as Node)) setOpenOn(null);
    };
    document.addEventListener("keydown", onKey, true);
    document.addEventListener("pointerdown", onPointer);
    return () => {
      document.removeEventListener("keydown", onKey, true);
      document.removeEventListener("pointerdown", onPointer);
    };
  }, [open]);

  return (
    <div
      className="user-menu"
      ref={wrap}
      // Tabbing past the last control closes the panel, so it does not stay over the page.
      onBlur={(e) => {
        if (open && e.relatedTarget instanceof Node && !wrap.current?.contains(e.relatedTarget)) setOpenOn(null);
      }}
    >
      <BareButton
        ref={button}
        className="user-menu-button"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpenOn(open ? null : pathname)}
      >
        <Avatar name={me.login} />
        <span className="visually-hidden">{t("userMenu.label")}:</span>{" "}
        <span className="user-menu-login">{me.login}</span>
        <Icon of={openIcon} className="user-menu-chevron" size={16} />
      </BareButton>
      {open && (
        <section id={id} aria-label={name} className="user-menu-panel">
          <div className="user-menu-who">
            <Avatar name={me.login} size="lg" />
            <span className="user-menu-identity">
              <span className="user-menu-name">{me.login}</span>
              <span className="user-menu-role">{t(`users.role_${me.role}`)}</span>
            </span>
          </div>
          <Link to="/account/security" className="user-menu-item" onClick={() => setOpenOn(null)}>
            <NavIcon page="security" />
            {t("nav.security")}
          </Link>
          <Link to="/account/notifications" className="user-menu-item" onClick={() => setOpenOn(null)}>
            <NavIcon page="notifications" />
            {t("nav.notifications")}
          </Link>
          <Link to={otherShell(location, ide)} replace state={shellChoice} className="user-menu-item user-menu-shell" onClick={() => setOpenOn(null)}>
            {t(ide ? "userMenu.oldView" : "userMenu.newView")}
          </Link>
          <div className="user-menu-fields">
            <LanguageSwitcher className="menu-field" />
            {themeChoice && <ThemeSwitcher />}
          </div>
          <BareButton className="user-menu-item" onClick={() => logout.mutate(undefined, { onError: (e) => isApiError(e, "network") && notify(coreErrorMessage(t, e)) })} disabled={logout.isPending}>
            <Icon of={signOutIcon} className="nav-icon" />
            {t("login.signOut")}
          </BareButton>
        </section>
      )}
    </div>
  );
}

function ThemeSwitcher() {
  const { t } = useTranslation();
  const id = useId();
  const [theme, setTheme] = useState<ThemeChoice>(readTheme);
  return (
    <span className="language-switcher menu-field">
      <label htmlFor={id}>{t("userMenu.theme")}</label>{" "}
      <Select
        id={id}
        value={theme}
        onChange={(e) => {
          const next = e.target.value as ThemeChoice;
          setTheme(next);
          saveTheme(next);
        }}
      >
        {THEMES.map((v) => (
          <option key={v} value={v}>
            {t(`userMenu.theme_${v}`)}
          </option>
        ))}
      </Select>
    </span>
  );
}
