package config

import "testing"

func TestCallsWebhookURL(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want bool
	}{
		{"beta", "http://teachers-http.teachers-beta.svc.cluster.local" + callsWebhookPath, true},
		{"production", "http://teachers-http.teachers.svc.cluster.local:80" + callsWebhookPath, true},
		{"previous release", "http://teachers-http.teachers.svc.cluster.local" + legacyCallsWebhookPath, true},
		{"local", "http://127.0.0.1:3001" + callsWebhookPath, true},
		{"unexpected port", "http://teachers-http.teachers.svc.cluster.local:8080" + callsWebhookPath, false},
		{"public HTTP", "http://example.test" + callsWebhookPath, false},
		{"unrelated path", "http://teachers-http.teachers-beta.svc.cluster.local/internal/v1/other", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := callsWebhookURL(tt.url); got != tt.want {
				t.Errorf("callsWebhookURL(%q) = %t, want %t", tt.url, got, tt.want)
			}
		})
	}
}
