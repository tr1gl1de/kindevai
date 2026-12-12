import { renderHook } from "@testing-library/react";
import { expect, it } from "vitest";
import { useFirstLoad } from "./useFirstLoad";

const q = (isLoading: boolean, failureCount = 0) => ({ isLoading, failureCount });

it("holds the page until every block has its first answer, and never again", () => {
  const { result, rerender } = renderHook((p: { a: ReturnType<typeof q>; b: ReturnType<typeof q> }) => useFirstLoad(p.a, p.b), {
    initialProps: { a: q(true), b: q(false) },
  });
  expect(result.current).toBe(true);
  rerender({ a: q(false), b: q(true) }); // b depends on a and starts after it
  expect(result.current).toBe(true);
  rerender({ a: q(false), b: q(false) });
  expect(result.current).toBe(false);
  rerender({ a: q(false), b: q(true) }); // e.g. a connection made later
  expect(result.current).toBe(false);
});

it("lets the page show when a query fails, though it is still being retried", () => {
  expect(renderHook(() => useFirstLoad(q(true, 1), q(false))).result.current).toBe(false);
});
