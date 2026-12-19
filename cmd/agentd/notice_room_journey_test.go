package main

import (
	"slices"
	"testing"
)

// A notices-only room goes through the real API and comes back as it was
// asked for: it wants notice and nothing else, and it keeps the people a
// notice may call (NT-022).
func TestNoticeRoom_throughTheAPI_keepsNoticeAndItsMentionList(t *testing.T) {
	world := newReadBackWorld(t)
	const path = "/admin/channels/notice-room"
	world.removeAtTheEnd(t, path)
	world.put(t, path, map[string]any{"kind": "slack", "token": "notice-room-bot-secret"})
	world.put(t, path+"/conversations/C-NOTICES", map[string]any{
		"company": "default", "area": "platform", "label": "ops", "mode": "announce",
		"wants":           []string{"notice"},
		"allowedMentions": []map[string]any{{"id": "S0123ABCDEF", "label": "csirt"}},
	})

	got, _ := world.get(t, path)
	rooms, _ := got["conversations"].([]any)
	if len(rooms) != 1 {
		t.Fatalf("conversations = %v, want the notices room", got["conversations"])
	}
	room, _ := rooms[0].(map[string]any)
	var wants []string
	for _, w := range asSlice(room["wants"]) {
		wants = append(wants, w.(string))
	}
	mentions := asSlice(room["allowedMentions"])
	if !slices.Equal(wants, []string{"notice"}) || len(mentions) != 1 {
		t.Fatalf("read back wants %v mentions %v, want [notice] and the csirt group", room["wants"], room["allowedMentions"])
	}
}

func asSlice(v any) []any {
	out, _ := v.([]any)
	return out
}
