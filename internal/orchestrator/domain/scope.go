package domain

import "strings"

// A conversation of the orchestrator (KIN-652) is known by one key: a project's chat by the project's id, a person's own
// main chat over all of their projects by MainChat. Project ids hold no colon, so the two never meet.

const mainPrefix = "user:"

// MainChat is the key of the person's own conversation.
func MainChat(userID string) string { return mainPrefix + userID }

// MainOwner is the person whose own conversation chat is; "" and false for a project's chat.
func MainOwner(chat string) (string, bool) {
	if id, ok := strings.CutPrefix(chat, mainPrefix); ok {
		return id, true
	}
	return "", false
}

// ProjectRef is a project a conversation reaches. Name and Slug are text people wrote.
type ProjectRef struct{ ID, Name, Slug string }
