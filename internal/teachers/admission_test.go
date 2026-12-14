package teachers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

func TestJoinFreshDecisionAfterUnavailableOrDenied(t *testing.T) {
	var count atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Identities []string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		switch count.Add(1) {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			_ = json.NewEncoder(w).Encode(body.Identities)
		default:
			_ = json.NewEncoder(w).Encode([]string{})
		}
	}))
	defer api.Close()
	s := &Server{http: api.Client()}
	s.cfg.TeachersCallWebhookURL = api.URL
	room := audience{call: uuid.NewString()}
	who := "account:" + uuid.NewString()
	for i, expected := range []bool{false, true, false} {
		ok, err := s.checkJoin(t.Context(), room, who)
		if ok != expected || (err != nil) != (i == 0) {
			t.Fatalf("request %d: allowed=%v err=%v", i, ok, err)
		}
	}
	if count.Load() != 3 {
		t.Fatal("stale authorization or retry at admission")
	}
}

func TestAdmissionBound(t *testing.T) {
	s := &Server{admission: admission{queued: 1024}}
	if allowed, err := s.checkJoin(context.Background(), audience{}, "account:"+uuid.NewString()); allowed || err == nil {
		t.Fatal("accepted a request above the queue limit")
	}
}
