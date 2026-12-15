package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
)

// CardStamp is what the agent reads of a card when it starts: its fields (Version), its comments and its files
// (KIN-385). Comments and Files list them by id with their latest change, in a stable order the repository picks.
type CardStamp struct {
	Version  int64
	Comments string
	Files    string
}

// Token is the card's run version: a short digest that changes with any of the stamp's parts. A run started from
// another token than the card's current one is refused, so a change made after the person looked does not slip in.
func (s CardStamp) Token() string {
	h := sha256.New()
	for _, part := range []string{strconv.FormatInt(s.Version, 10), s.Comments, s.Files} {
		h.Write([]byte(strconv.Itoa(len(part)) + ":" + part + ";"))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
