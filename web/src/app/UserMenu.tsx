import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";
import type { Me } from "../api/types";
import { useLogout } from "../features/identity/api";
import { LanguageSwitcher } from "../i18n/LanguageSwitcher";
import { readTheme, saveTheme, THEMES, type ThemeChoice } from "../ui/theme";
import { NavIcon } from "./NavIcon";
import { Icon } from "../ui/Icon";

/** Two letters for the avatar: the first letters of the login's first two words, else its first two letters. */
export function initials(login: string): string {
  const words = login.split(/[\s._@-]+/).filter(Boolean).map((w) => Array.from(w));
  const [first = [], second] = words;
  return (second ? [first[0], second[0]] : first.slice(0, 2)).join("").toUpperCase() || Array.from(login)[0] || "?";
}

/**
 * The header's user menu (KIN-157): a disclosure button (avatar initials and login) whose panel holds who is signed in,
 * the account page, language, theme (not in Telegram, which sets its own) and sign-out. Escape closes it and returns
 * focus to the button; a press outside it and choosing a page close it.
 */
export function UserMenu({ me, themeChoice }: { me: Me; themeChoice: boolean }) {
  const { t } = useTranslation();
  const id = useId();
  const logout = useLogout();
  // Open for the page it was opened on: any navigation closes it.
  const { pathname } = useLocation();
  const [openOn, setOpenOn] = useState<string | null>(null);
  const open = openOn === pathname;
  const wrap = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const name = t("userMenu.named", { login: me.login });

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
      <button
        ref={button}
        type="button"
        className="user-menu-button"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpenOn(open ? null : pathname)}
      >
        <span className="avatar" aria-hidden="true">
          {initials(me.login)}
        </span>
        <span className="visually-hidden">{t("userMenu.label")}:</span>{" "}
        <span className="user-menu-login">{me.login}</span>
        <Icon name="chevronDown" className="user-menu-chevron" />
      </button>
      {open && (
        <section id={id} aria-label={name} className="user-menu-panel">
          <div className="user-menu-who">
            <span className="avatar avatar-lg" aria-hidden="true">
              {initials(me.login)}
            </span>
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
            <NavIcon page="alerts" />
            {t("nav.notifications")}
          </Link>
          <div className="user-menu-fields">
            <LanguageSwitcher className="menu-field" />
            {themeChoice && <ThemeSwitcher />}
          </div>
          <button type="button" className="user-menu-item" onClick={() => logout.mutate()} disabled={logout.isPending}>
            <Icon name="signOut" className="nav-icon" strokeWidth={1.75} />
            {t("login.signOut")}
          </button>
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
      <select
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
      </select>
    </span>
  );
}
