import { useQuery } from "@tanstack/react-query";
import { fetchHealth } from "../../api/client";
import { devBuild } from "./build";

/**
 * Demo mode (KIN-154): the Control Plane serves the fake demo dataset of `make demo`. It is a property of the data
 * directory, reported by /api/health; a regular installation never has it.
 */
export function useDemo(): boolean {
  const health = useQuery({ queryKey: ["health"], queryFn: ({ signal }) => fetchHealth(signal), staleTime: Infinity });
  return health.data?.demo === true;
}

/** The mock planner controls are for the demo and for developers only: hidden in a production build otherwise. */
export function useMockControls(): boolean {
  return useDemo() || devBuild();
}
