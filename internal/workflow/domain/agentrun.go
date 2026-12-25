package domain

// Holds reports whether runnerID holds the step's current claim under fence: the attempt that token stands for is the
// one that runs (claimed counts, as its CLI may connect before the start is reported). False once the attempt ended,
// was retried or its lease ran out.
func (s Step) Holds(runnerID string, fence int64) bool {
	return (s.State == StepClaimed || s.State == StepRunning) && s.RunnerID == runnerID && s.Fence == fence
}
