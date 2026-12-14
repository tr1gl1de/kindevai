import { useCallback, useEffect, useRef, useState } from "react";

/**
 * Code the Overview asks for after its first view (KIN-273), so the first visit does not carry it: undefined while it is
 * on its way, null when it did not arrive. `load` must be stable.
 */
export function useOnDemand<T>(load: () => Promise<T>, needed = true): { got: T | null | undefined; retry: () => void } {
  const [got, setGot] = useState<{ value: T | null }>();
  // The user may leave before it arrives: then nobody is there to take it.
  const here = useRef(false);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);
  const run = useCallback(() => {
    const take = (value: T | null) => here.current && setGot({ value });
    load().then(take, () => take(null));
  }, [load]);
  useEffect(() => {
    if (needed) run();
  }, [needed, run]);
  return { got: got?.value, retry: run };
}
