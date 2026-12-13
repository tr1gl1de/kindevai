import { Suspense, useEffect, type ReactNode } from "react";
import { ChunkErrorBoundary } from "../../app/ChunkErrorBoundary";
import { page } from "../../app/page";
import { useSetupGuide } from "./guide";

// KIN-282: most visits find the setup finished or hidden, so the checklist and its strings are not in the first visit's JS.
const SetupChecklist = page(() => import("./SetupChecklist"), "SetupChecklist");

/**
 * Overview: the "Finish setup N/6" checklist for the Owner until the first task reached a pull request or the guide was
 * dismissed (KIN-146, KIN-282): each step from the real state, linking into its step of the guide.
 */
export function SetupBanner({ onSettled, primary = true, fallback = null }: {
  onSettled?: () => void;
  /** Its button is the page's main one (KIN-273): not while something else waits for the user. */
  primary?: boolean;
  /** Shown in its place while the checklist is dismissed or cannot be read. */
  fallback?: ReactNode;
}) {
  const guide = useSetupGuide();
  // KIN-187 (onSettled must be a stable callback): the Overview reveals its content once it knows whether the banner shows, so nothing moves under it.
  const hidden = guide.isError || guide.data?.dismissed === true || guide.data?.hasPullRequest === true;
  useEffect(() => {
    if (hidden) onSettled?.();
  }, [hidden, onSettled]);
  if (hidden) return fallback;
  return guide.data ? (
    <ChunkErrorBoundary quiet>
      <Suspense fallback={null}>
        <SetupChecklist onSettled={onSettled} primary={primary} fallback={fallback} />
      </Suspense>
    </ChunkErrorBoundary>
  ) : null;
}
