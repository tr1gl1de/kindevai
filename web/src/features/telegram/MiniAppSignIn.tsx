import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { ErrorState, Loading } from "../../ui/feedback";
import { coreErrorMessage } from "../../ui/coreErrors";
import { AuthLayout } from "../identity/AuthLayout";
import { LoginPage } from "../identity/LoginPage";
import { useMiniAppLogin } from "./queries";

/** Signs in from the Mini App with Telegram's signed initData; explains what to do if the account is not linked. */
export function MiniAppSignIn({ initData }: { initData: string }) {
  const { t } = useTranslation();
  const login = useMiniAppLogin();
  const [withPassword, setWithPassword] = useState(false);
  const started = useRef(false);
  useEffect(() => {
    if (started.current) return; // once per start, also under StrictMode
    started.current = true;
    login.mutate(initData);
  }, [initData, login]);

  if (withPassword) return <LoginPage />;
  const notLinked = isApiError(login.error, "telegram_not_linked");
  return (
    <AuthLayout title={notLinked ? t("telegram.notLinkedTitle") : t("telegram.signInTitle")} mark={login.isError && !notLinked ? "none" : "kibi"}>
      {(login.isPending || login.isIdle) && <Loading label={t("telegram.signingIn")} />}
      {notLinked && (
        <>
          <p>{t("telegram.notLinkedText")}</p>
          <div className="form-actions">
            <Button variant="primary" onClick={() => setWithPassword(true)}>
              {t("telegram.signInWithPassword")}
            </Button>
          </div>
        </>
      )}
      {login.isError && !notLinked && (
        <ErrorState
          message={coreErrorMessage(t, login.error)}
          onRetry={isApiError(login.error, "telegram_auth_expired") ? undefined : () => login.mutate(initData)}
        />
      )}
    </AuthLayout>
  );
}
