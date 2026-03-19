package gateway

import (
	"net/http"
	"testing"
)

func TestWriteHeadersReplacesExistingValuesForDuplicateKeys(t *testing.T) {
	dst := make(http.Header)
	dst.Add("Content-Type", "application/json")
	dst.Add("X-Test", "old")

	writeHeaders(dst, http.Header{
		"Content-Type": []string{"text/plain"},
		"X-Test":       []string{"new-a", "new-b"},
	})

	if got := dst.Values("Content-Type"); len(got) != 1 || got[0] != "text/plain" {
		t.Fatalf("expected Content-Type to be replaced, got %#v", got)
	}
	if got := dst.Values("X-Test"); len(got) != 2 || got[0] != "new-a" || got[1] != "new-b" {
		t.Fatalf("expected X-Test values to be replaced, got %#v", got)
	}
}
