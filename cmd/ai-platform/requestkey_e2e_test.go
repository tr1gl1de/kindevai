package main

import (
	"net/http"
	"testing"
	"time"
)

// KIN-397 AC (Telegram Mini App, new task form, card from the board), end to end through the served Control Plane: a
// "create" retried with the submission's key after its answer was lost gets what the first try made, from the Mini App
// as from the website (the same person, another device), and a card likewise; without the key every try creates.
func TestCreateRetriesWithTheSameKeyMakeOneTaskAndOneCard(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, true)
	s.owner.must(200, "PUT", "/api/telegram/settings", map[string]string{"botUsername": "kindev_test_bot",
		"appShortName": "app", "botToken": secBotToken})
	now := time.Now()
	s.owner.must(200, "POST", "/api/telegram/link/web", map[string]string{"tgAuthResult": tgWebAuth(secBotToken, 5151, now),
		"password": secOwnerPass})
	mini := s.client(t)
	mini.must(200, "POST", "/api/telegram/login", map[string]string{"initData": tgInitData(secBotToken, 5151, now)})
	project := s.owner.must(201, "POST", "/api/projects", map[string]string{"name": "Web", "slug": "web"}).body["id"].(string)

	const key = "0b6c7d1e-2f3a-4b5c-8d9e-0a1b2c3d4e5f"
	task := map[string]string{"projectId": project, "title": "Receipt link", "requestKey": key}
	taskID := func(r secResp) string {
		t.Helper()
		id, _ := r.body["task"].(map[string]any)["id"].(string)
		if id == "" {
			t.Fatalf("no task in %s", r.raw)
		}
		return id
	}
	first := taskID(mini.must(http.StatusCreated, "POST", "/api/tasks", task))
	if again := taskID(mini.must(http.StatusCreated, "POST", "/api/tasks", task)); again != first {
		t.Fatalf("the Mini App's retry made a second task: %s, %s", first, again)
	}
	if web := taskID(s.owner.must(http.StatusCreated, "POST", "/api/tasks", task)); web != first {
		t.Fatalf("the website's retry made a second task: %s, %s", first, web)
	}
	delete(task, "requestKey")
	if other := taskID(mini.must(http.StatusCreated, "POST", "/api/tasks", task)); other == first {
		t.Fatal("tasks without a key are one")
	}

	card := map[string]string{"title": "Refund page", "requestKey": key}
	path := "/api/projects/" + project + "/issues"
	one := s.owner.must(http.StatusCreated, "POST", path, card).body["key"]
	if two := mini.must(http.StatusCreated, "POST", path, card).body["key"]; one == nil || two != one {
		t.Fatalf("the card's retry made a second card: %v, %v", one, two)
	}
	mini.must(http.StatusUnprocessableEntity, "POST", "/api/tasks", map[string]string{"projectId": project, "title": "x", "requestKey": "bad"})
}
