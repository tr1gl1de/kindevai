import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { AuthLayout } from "./AuthLayout";
import { ChangePasswordForm } from "./ChangePasswordForm";
import { useLogout } from "./api";
import { Button } from "../../ui/Button";

/** Shown instead of the app while the account still has a temporary password. */
export function ForcedPasswordChange() {
  const { t } = useTranslation();
  const logout = useLogout();
  const navigate = useNavigate();
  return (
    <AuthLayout title={t("account.forcedTitle")}>
      <p>{t("account.forcedIntro")}</p>
      <ChangePasswordForm temporary onDone={() => navigate("/projects")} />
      <p>
        <Button variant="ghost" onClick={() => logout.mutate()}>
          {t("login.signOut")}
        </Button>
      </p>
    </AuthLayout>
  );
}
