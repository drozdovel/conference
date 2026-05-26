package transcription

import "testing"

func TestIsPunctuationOnly(t *testing.T) {
	tests := []struct {
		text string
		want bool
	}{
		{"...", true},
		{" … ", true},
		{"", true},
		{"Играет музыка.", false},
		{"123", false},
	}
	for _, tc := range tests {
		if got := isPunctuationOnly(tc.text); got != tc.want {
			t.Fatalf("isPunctuationOnly(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}

func TestFilterHallucinationsDropsPunctuationOnlySegments(t *testing.T) {
	kept, dropped := filterHallucinations([]apiSegment{
		{Text: "..."},
		{Text: " Нормальная речь."},
	})
	if dropped != 1 {
		t.Fatalf("dropped = %d, want 1", dropped)
	}
	if len(kept) != 1 || kept[0].Text != " Нормальная речь." {
		t.Fatalf("kept = %+v", kept)
	}
}
