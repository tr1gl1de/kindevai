// KIN-409: the poll interval's range (integrations domain.MinPollSeconds / MaxPollSeconds / DefaultPollSeconds);
// intakeLimits.contract.test.ts compares it with internal/integrations/domain/testdata/intake_limits.golden.json.
export const POLL_SECONDS = { min: 15, max: 3600, default: 60 } as const;
