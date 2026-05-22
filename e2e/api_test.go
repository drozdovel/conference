//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

const defaultBaseURL = "http://127.0.0.1:18080"

type apiClient struct {
	baseURL string
	http    *http.Client
}

func TestBasicAPIFlow(t *testing.T) {
	c := apiClient{
		baseURL: strings.TrimRight(env("E2E_BASE_URL", defaultBaseURL), "/"),
		http:    &http.Client{Timeout: 10 * time.Second},
	}

	c.do(t, http.MethodGet, "/healthz", "", nil, http.StatusOK, nil)
	c.do(t, http.MethodGet, "/readyz", "", nil, http.StatusOK, nil)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var auth struct {
		Token   string `json:"token"`
		User    user   `json:"user"`
		Company struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"company"`
	}
	c.do(t, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"companyName": "E2E Company " + suffix,
		"name":        "E2E Admin",
		"email":       "e2e+" + suffix + "@example.test",
		"password":    "correct-horse-battery-staple",
	}, http.StatusOK, &auth)
	if auth.Token == "" || auth.User.ID == "" || auth.Company.ID == "" {
		t.Fatalf("register returned incomplete auth payload: %+v", auth)
	}

	var me struct {
		User    user `json:"user"`
		Company struct {
			ID string `json:"id"`
		} `json:"company"`
	}
	c.do(t, http.MethodGet, "/api/v1/auth/me", auth.Token, nil, http.StatusOK, &me)
	if me.User.ID != auth.User.ID || me.Company.ID != auth.Company.ID {
		t.Fatalf("me mismatch: got user=%q company=%q, want user=%q company=%q",
			me.User.ID, me.Company.ID, auth.User.ID, auth.Company.ID)
	}

	var teammate user
	c.do(t, http.MethodPost, "/api/v1/admin/users", auth.Token, map[string]any{
		"name":     "E2E Member",
		"email":    "e2e-member+" + suffix + "@example.test",
		"password": "correct-horse-battery-staple",
		"role":     "member",
	}, http.StatusCreated, &teammate)
	if teammate.ID == "" || teammate.Role != "member" {
		t.Fatalf("create user returned unexpected payload: %+v", teammate)
	}

	var createdRoom roomDTO
	c.do(t, http.MethodPost, "/api/v1/admin/rooms", auth.Token, map[string]any{
		"name":            "E2E Room " + suffix,
		"description":     "created by API e2e",
		"maxParticipants": 8,
	}, http.StatusCreated, &createdRoom)
	if createdRoom.ID == "" || createdRoom.Slug == "" {
		t.Fatalf("create room returned unexpected payload: %+v", createdRoom)
	}

	var rooms []roomDTO
	c.do(t, http.MethodGet, "/api/v1/admin/rooms", auth.Token, nil, http.StatusOK, &rooms)
	if !containsRoom(rooms, createdRoom.ID) {
		t.Fatalf("created room %s not found in room list: %+v", createdRoom.ID, rooms)
	}

	var public publicRoom
	c.do(t, http.MethodGet, "/api/v1/rooms/"+createdRoom.Slug, "", nil, http.StatusOK, &public)
	if public.Slug != createdRoom.Slug || public.RequiresPassword || public.WaitingRoom {
		t.Fatalf("public room mismatch: %+v", public)
	}

	var join joinResult
	c.eventually(t, 45*time.Second, func() error {
		return c.tryDo(http.MethodPost, "/api/v1/rooms/"+createdRoom.Slug+"/join", "", map[string]any{
			"name":     "E2E Guest",
			"password": "",
		}, http.StatusOK, &join)
	})
	if join.Status != "admitted" || join.Join == nil ||
		join.Join.Token == "" || join.Join.ChatToken == "" ||
		join.Join.RoomName != createdRoom.Slug || join.Join.WSURL == "" {
		t.Fatalf("join returned unexpected payload: %+v", join)
	}

	var minted struct {
		Secret string `json:"secret"`
		Token  struct {
			ID   string `json:"id"`
			Role string `json:"role"`
		} `json:"token"`
	}
	c.do(t, http.MethodPost, "/api/v1/admin/api-tokens", auth.Token, map[string]any{
		"name":          "E2E token " + suffix,
		"expiresInDays": 1,
	}, http.StatusCreated, &minted)
	// The token acts as the calling user, so it inherits their role — admin.
	if !strings.HasPrefix(minted.Secret, "cft_") || minted.Token.ID == "" || minted.Token.Role != "admin" {
		t.Fatalf("api token response unexpected: %+v", minted)
	}

	var roomsByToken []roomDTO
	c.do(t, http.MethodGet, "/api/v1/admin/rooms", minted.Secret, nil, http.StatusOK, &roomsByToken)
	if !containsRoom(roomsByToken, createdRoom.ID) {
		t.Fatalf("api token could not list created room %s: %+v", createdRoom.ID, roomsByToken)
	}

	// Private rooms are invisible to a company member who was not granted
	// access — even though they share the company.
	var memberAuth struct {
		Token string `json:"token"`
	}
	c.do(t, http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"email":    "e2e-member+" + suffix + "@example.test",
		"password": "correct-horse-battery-staple",
	}, http.StatusOK, &memberAuth)

	var privateRoom roomDTO
	c.do(t, http.MethodPost, "/api/v1/admin/rooms", auth.Token, map[string]any{
		"name":            "E2E Private " + suffix,
		"privateSessions": true,
	}, http.StatusCreated, &privateRoom)
	if !privateRoom.PrivateSessions {
		t.Fatalf("private room not marked private: %+v", privateRoom)
	}

	var memberRooms []roomDTO
	c.do(t, http.MethodGet, "/api/v1/admin/rooms", memberAuth.Token, nil, http.StatusOK, &memberRooms)
	if containsRoom(memberRooms, privateRoom.ID) {
		t.Fatalf("private room %s leaked into a non-member's room list", privateRoom.ID)
	}
	c.do(t, http.MethodGet, "/api/v1/admin/rooms/"+privateRoom.ID, memberAuth.Token, nil, http.StatusNotFound, nil)

	// Granting the member access makes the room reachable for them.
	c.do(t, http.MethodPatch, "/api/v1/admin/rooms/"+privateRoom.ID, auth.Token, map[string]any{
		"memberIds": []string{teammate.ID},
	}, http.StatusOK, nil)
	c.do(t, http.MethodGet, "/api/v1/admin/rooms/"+privateRoom.ID, memberAuth.Token, nil, http.StatusOK, nil)

	var sessions struct {
		Items []any `json:"items"`
		Total int   `json:"total"`
		Limit int   `json:"limit"`
	}
	c.do(t, http.MethodGet, "/api/v1/admin/sessions?limit=5", auth.Token, nil, http.StatusOK, &sessions)
	if sessions.Limit <= 0 {
		t.Fatalf("sessions page returned invalid pagination: %+v", sessions)
	}
}

type user struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

type roomDTO struct {
	ID              string   `json:"id"`
	Slug            string   `json:"slug"`
	Name            string   `json:"name"`
	OwnerID         string   `json:"ownerId"`
	PrivateSessions bool     `json:"privateSessions"`
	MemberIDs       []string `json:"memberIds"`
}

type publicRoom struct {
	Slug             string `json:"slug"`
	RequiresPassword bool   `json:"requiresPassword"`
	WaitingRoom      bool   `json:"waitingRoom"`
}

type joinResult struct {
	Status string `json:"status"`
	Join   *struct {
		Token     string `json:"token"`
		WSURL     string `json:"wsUrl"`
		RoomName  string `json:"roomName"`
		Identity  string `json:"identity"`
		ChatToken string `json:"chatToken"`
		IsHost    bool   `json:"isHost"`
	} `json:"join"`
}

func (c apiClient) do(t *testing.T, method, path, token string, body any, want int, out any) {
	t.Helper()
	if err := c.tryDo(method, path, token, body, want, out); err != nil {
		t.Fatal(err)
	}
}

func (c apiClient) tryDo(method, path, token string, body any, want int, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal %s %s body: %w", method, path, err)
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequest(method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("build %s %s request: %w", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("read %s %s response: %w", method, path, err)
	}
	if resp.StatusCode != want {
		return fmt.Errorf("%s %s: got HTTP %d, want %d, body: %s",
			method, path, resp.StatusCode, want, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode %s %s response %q: %w", method, path, string(raw), err)
		}
	}
	return nil
}

func (c apiClient) eventually(t *testing.T, timeout time.Duration, fn func() error) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		if err := fn(); err == nil {
			return
		} else {
			last = err
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("condition did not pass within %s: %v", timeout, last)
}

func containsRoom(rooms []roomDTO, id string) bool {
	for _, r := range rooms {
		if r.ID == id {
			return true
		}
	}
	return false
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
