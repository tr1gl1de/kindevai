import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation, useNavigate } from "react-router";
import { isApiError } from "../../api/client";
import { errorMessage } from "../../ui/errors";
import { FormAlert, Loading, PageHeading } from "../../ui/feedback";
import { useReturnFromGitHub } from "./api";
import { takeStart } from "./leave";

/**
 * /integrations/github/callback (KIN-280): GitHub sends the Owner back here with ?code&state. Both are read once, taken
 * out of the address bar and posted to the server, which accepts them only in the session that left for GitHub.
 */
export function GitHubCallbackPage() {
  const { t } = useTranslation();
  const location = useLocation();
  const navigate = useNavigate();
  const [params] = useState(() => {
    const q = new URLSearchParams(location.search);
    return { code: q.get("code") ?? "", state: q.get("state") ?? "" };
  });
  const complete = !!params.code && !!params.state;
  const back = useReturnFromGitHub();
  const started = useRef(false);

  useEffect(() => {
    if (started.current) return; // once, also under StrictMode
    started.current = true;
    if (location.search) void navigate(location.pathname, { replace: true }); // never leave the code in history
    if (complete) back.mutate(params, { onSuccess: () => void navigate(takeStart(), { replace: true }) });
  }, [back, complete, location.pathname, location.search, navigate, params]);

  let failure: string | undefined;
  if (!complete) failure = t("githubConnect.return_incomplete");
  else if (isApiError(back.error, "manifest_state")) failure = t("githubConnect.return_state");
  else if (back.isError) failure = errorMessage(t, back.error);

  return (
    <>
      <PageHeading>{t("githubConnect.returnTitle")}</PageHeading>
      {failure ? (
        <>
          <FormAlert message={failure} />
          <p>{t("githubConnect.return_leftover")}</p>
          <p>
            <Link className="tap-link" to="/integrations">{t("githubConnect.return_back")}</Link>
          </p>
        </>
      ) : (
        <Loading label={t("githubConnect.exchanging")} />
      )}
    </>
  );
}
