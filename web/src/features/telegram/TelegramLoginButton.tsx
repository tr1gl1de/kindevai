import { useTranslation } from "react-i18next";
import { setTelegramWebIntent, type TelegramWebIntent } from "./queries";
import { Icon } from "../../ui/Icon";
import "./telegram.css";

/**
 * Opens Telegram Login (oauth.telegram.org) in this tab: no Telegram script runs on our pages (CSP stays 'self').
 * Telegram returns to /login/telegram, which reads the intent remembered here.
 */
export function TelegramLoginButton({ authUrl, intent, label, divider = false }: {
  authUrl: string;
  intent: TelegramWebIntent;
  label?: string;
  /** Precede the button with an "or" divider (after another way to do the same). */
  divider?: boolean;
}) {
  const { t } = useTranslation();
  const button = (
    <a className="button tg-login" href={authUrl} onClick={() => setTelegramWebIntent(intent)}>
      <Icon className="tg-login-icon">
        <path
          fill="currentColor"
          stroke="none"
          d="M21.9 4.3 18.8 19c-.2 1-.8 1.3-1.7.8l-4.6-3.4-2.2 2.1c-.2.2-.5.5-1 .5l.3-4.7 8.6-7.8c.4-.3-.1-.5-.6-.2L6.9 13l-4.6-1.4c-1-.3-1-1 .2-1.5L20.5 3.2c.8-.3 1.6.2 1.4 1.1Z"
        />
      </Icon>
      {label ?? t("telegramWeb.signIn")}
    </a>
  );
  if (!divider) return button;
  return (
    <>
      <p className="tg-login-divider">{t("telegramWeb.or")}</p>
      {button}
    </>
  );
}
