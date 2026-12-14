import type { ReactNode } from "react";
import { LanguageSwitcher } from "../../i18n/LanguageSwitcher";
import { AuthHero, type AuthMark } from "../../ui/AuthHero";
import { BrandLogo } from "../../ui/BrandLogo";
import "./identity.css";

/**
 * The one layout of the signed-out screens (sign-in, setup wizard, invitation, recovery, Telegram sign-in and linking,
 * forced password change; KIN-187): the logo and language switcher, then a centred column headed by the AuthHero.
 */
export function AuthLayout({ title, mark, children }: { title: string; mark?: AuthMark; children: ReactNode }) {
  return (
    <div className="auth-layout">
      <header className="auth-header">
        <span className="brand">
          <BrandLogo />
        </span>
        <LanguageSwitcher />
      </header>
      <main id="main" className="auth-card">
        <AuthHero title={title} mark={mark} />
        {children}
      </main>
    </div>
  );
}
