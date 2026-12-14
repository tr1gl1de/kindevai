import { useTranslation } from "react-i18next";
import { PageHeading } from "../../ui/feedback";
import { NotificationsSection } from "../alerts/NotificationsSection";

/** Account → Notifications: what the bot sends you in Telegram. Sign-in methods live on the Security page (KIN-151). */
export function AccountPage() {
  const { t } = useTranslation();
  return (
    <div className="narrow">
      <PageHeading>{t("nav.notifications")}</PageHeading>
      <NotificationsSection />
    </div>
  );
}
