package rooms

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRoomPassword(t *testing.T) {
	password := strings.Repeat("a", 80) + "b"
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	room := Room{PasswordHash: hash, RequiresPassword: true}
	if !room.MatchesPassword(password) || room.MatchesPassword(strings.Repeat("a", 80)+"c") {
		t.Fatal("password verification must use the full password")
	}
	encoded, err := json.Marshal(room)
	if err != nil {
		t.Fatal(err)
	}
	var response map[string]any
	if err := json.Unmarshal(encoded, &response); err != nil {
		t.Fatal(err)
	}
	if response["requiresPassword"] != true || strings.Contains(string(encoded), hash) {
		t.Fatal("room must expose only whether a password is set")
	}
}
