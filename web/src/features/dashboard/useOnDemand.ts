import { useCallback, useEffect, useState } from "react";

/**
 * Code the Overview asks for after its first view (KIN-273), so the first visit does not carry it: undefined while it is
 * on its way, null when it did not arrive. `load` must be stable.
 */
export function useOnDemand<T>(load: () => Promise<T>, needed = true): { got: T | null | undefined; retry: () => void } {
  const [got, setGot] = useState<{ value: T | null }>();
  const run = useCallback(() => {
    load().then(
      (value) => setGot({ value }),
      () => setGot({ value: null }),
    );
  }, [load]);
  useEffect(() => {
    if (needed) run();
  }, [needed, run]);
  return { got: got?.value, retry: run };
}
