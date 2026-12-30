package domain

// Relations is what a list row or a card says about its links in numbers (KIN-688). Links of kind relates are not counted.
type Relations struct {
	BlockedBy    int // open cards blocking the card
	Blocks       int // open cards the card blocks while it is open itself
	Subtasks     int
	SubtasksDone int
	Parent       bool
}

// LinkEnd is one link as it reads from the card Issue (Link.KindFrom), with whether either end is done.
type LinkEnd struct {
	Issue, Kind         string
	SelfDone, OtherDone bool
}

// SummarizeLinks counts the links of each card; a card with nothing to count has no entry.
func SummarizeLinks(ends []LinkEnd) map[string]Relations {
	out := map[string]Relations{}
	for _, e := range ends {
		r := out[e.Issue]
		switch {
		case e.Kind == kindBlockedBy && !e.OtherDone:
			r.BlockedBy++
		case e.Kind == string(LinkBlocks) && !e.SelfDone && !e.OtherDone:
			r.Blocks++
		case e.Kind == string(LinkParent):
			r.Subtasks++
			if e.OtherDone {
				r.SubtasksDone++
			}
		case e.Kind == kindSubtask:
			r.Parent = true
		default:
			continue
		}
		out[e.Issue] = r
	}
	return out
}
