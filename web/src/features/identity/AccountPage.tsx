import { useState } from "react";
import { useTranslation } from "react-i18next";
import { PageHeading } from "../../ui/feedback";
import { useNotify } from "../../ui/notify";
import { useMe } from "./api";
import { ChangePasswordForm } from "./ChangePasswordForm";
import { TelegramLinkSection } from "../telegram/TelegramLinkSection";
import { NotificationsSection } from "../alerts/NotificationsSection";

export function AccountPage() {
  const { t } = useTranslation();
  const notify = useNotify();
  const [round, setRound] = useState(0); // remount the form to clear the fields after a change
  const first = useMe(false).data?.hasPassword === false; // passwordless account (KIN-170)
  return (
    <div className="narrow">
      <PageHeading>{t("account.pageTitle")}</PageHeading>
      <h2>{first ? t("account.firstTitle") : t("account.title")}</h2>
      {first && <p>{t("account.firstIntro")}</p>}
      <ChangePasswordForm
        key={`${round}-${first}`}
        temporary={false}
        firstPassword={first}
        onDone={(wasFirst) => {
          notify(wasFirst ? t("account.firstSet") : t("account.changed"));
          setRound((r) => r + 1);
        }}
      />
      <TelegramLinkSection />
      <NotificationsSection />
    </div>
  );
}
