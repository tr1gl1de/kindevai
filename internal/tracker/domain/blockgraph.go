package domain

// BlockGraph answers "what really holds this card" and "how much does it hold up" over the open blocks links of
// the boards (KIN-244): both ends of a link are cards that are not done. Links form no cycles (CheckBlocksCycle);
// a cycle that slipped in is cut, never followed forever.
type BlockGraph struct {
	blocks    map[string][]string // card -> the cards it blocks
	blockedBy map[string][]string // card -> the cards that block it, in link order
	next      map[string]string   // card -> its blocker on the longest way to a root ("" = a root)
	depth     map[string]int      // cards on that way, the card itself included; 0 while it is being computed
	held      map[string]int      // HoldsUp, computed once per card
}

// NewBlockGraph indexes the links of kind blocks.
func NewBlockGraph(links []Link) *BlockGraph {
	g := &BlockGraph{blocks: map[string][]string{}, blockedBy: map[string][]string{}, next: map[string]string{},
		depth: map[string]int{}, held: map[string]int{}}
	for _, l := range links {
		if l.Kind == LinkBlocks {
			g.blocks[l.From] = append(g.blocks[l.From], l.To)
			g.blockedBy[l.To] = append(g.blockedBy[l.To], l.From)
		}
	}
	return g
}

func (g *BlockGraph) reach(id string) int {
	if d, seen := g.depth[id]; seen {
		return d
	}
	g.depth[id] = 0
	best := 0
	for _, b := range g.blockedBy[id] {
		if d := g.reach(b); d > best {
			best, g.next[id] = d, b
		}
	}
	g.depth[id] = best + 1
	return best + 1
}

// Chain is the longest way from the card up to a card nothing blocks: the card first, the root blocker last. A card
// without blockers is its own root.
func (g *BlockGraph) Chain(id string) []string {
	g.reach(id)
	out := []string{id}
	for n := g.next[id]; n != "" && len(out) <= len(g.depth); n = g.next[n] {
		out = append(out, n)
	}
	return out
}

// MaxHeldUp bounds HoldsUp: a card that holds up more counts as holding up that many.
const MaxHeldUp = 1000

// HoldsUp counts the distinct open cards that cannot go on before the card does, directly or through other cards.
func (g *BlockGraph) HoldsUp(id string) int {
	if n, ok := g.held[id]; ok {
		return n
	}
	seen := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 && len(seen) <= MaxHeldUp {
		x := queue[0]
		queue = queue[1:]
		for _, b := range g.blocks[x] {
			if !seen[b] && len(seen) <= MaxHeldUp {
				seen[b] = true
				queue = append(queue, b)
			}
		}
	}
	g.held[id] = len(seen) - 1
	return len(seen) - 1
}
