import "@testing-library/jest-dom/vitest";
import { cleanup, configure } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, beforeEach } from "vitest";
import { reached } from "../api/connection";
import { forgetDrafts } from "../features/request/forget";
import "./dialog";
import "./resizeObserver";
import { server } from "./msw";
import { dropNotifications, trackNotifications } from "./notifications";

// KIN-82: findBy*/waitFor give up after 1 s by default; an MSW round trip plus a React render can exceed that when
// the machine is loaded (make test runs Go -race in parallel). 5 s also covers one background poll (1.5 s) under
// load and stays below the per-test timeout in vite.config.ts. Passing checks return as soon as they succeed.
configure({ asyncUtilTimeout: 5_000 });

trackNotifications();

// KIN-396: the hybrid shell is the default; the suites written for the classic frame keep testing it (?shell=classic),
// and the workbench's own suites choose the hybrid (features/workbench).
beforeEach(() => {
  if (typeof sessionStorage !== "undefined") sessionStorage.setItem("kindevai.shell", "classic"); // node-environment files have none
});

beforeAll(() => server.listen({ onUnhandledFrame: "error" }));
afterEach(() => {
  cleanup();
  dropNotifications();
  forgetDrafts(); // KIN-369: what a test wrote into a form
  server.resetHandlers();
  reached(); // KIN-581: the next test starts with a network
});
afterAll(() => server.close());
