import { Suspense } from "react";
import { ChunkErrorBoundary } from "./ChunkErrorBoundary";
import { page } from "./page";

// KIN-282: loads after the first visit's JS, with the strings it needs.
const SetupMenuCard = page(() => import("../features/setup/SetupMenuCard"), "SetupMenuCard");

/** "Setup 3 of 6" for the Owner, in the sidebar and in "More". Without its chunk the menu is whole: Settings has the guide. */
export function SetupReminder({ onClick }: { onClick?: () => void }) {
  return (
    <ChunkErrorBoundary quiet>
      <Suspense fallback={null}>
        <SetupMenuCard onClick={onClick} />
      </Suspense>
    </ChunkErrorBoundary>
  );
}
