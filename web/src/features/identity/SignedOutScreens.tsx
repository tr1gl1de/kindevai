import { MiniAppSignIn } from "../telegram/MiniAppSignIn";
import { LoginPage } from "./LoginPage";

/** What only a signed-out person sees at the app's own addresses (KIN-605): one chunk, loaded by signedOutGate.tsx. */
export function SignedOutScreens({ initData }: { initData?: string }) {
  return initData === undefined ? <LoginPage /> : <MiniAppSignIn initData={initData} />;
}
