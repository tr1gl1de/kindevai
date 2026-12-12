import { Suspense } from "react";
import { Outlet, useLocation } from "react-router";
import { Skeleton } from "../ui/Skeleton";
import { ChunkErrorBoundary } from "./ChunkErrorBoundary";

/** The page inside a layout that stays on screen (tabs, the settings navigation): it loads and fails on its own. */
export function SectionPages() {
  const { pathname } = useLocation();
  return (
    <ChunkErrorBoundary key={pathname}>
      <Suspense fallback={<Skeleton variant="page" />}>
        <Outlet />
      </Suspense>
    </ChunkErrorBoundary>
  );
}
