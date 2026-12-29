package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestXRPayWatchFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	now := time.Unix(1700000000, 0)
	if watchHealthy(path, now) {
		t.Fatal("missing report accepted")
	}
	for _, caseData := range []struct {
		data string
		want bool
	}{
		{`{"status":"OK","last":1699999950,"last_sent":1699999949,"consecutive":2,"incident":""}`, true},
		{`{"status":"OK","last":1699999790,"last_sent":1699999790,"consecutive":3}`, false},
		{`{"status":"OK","last":1700000001,"last_sent":1700000000,"consecutive":3}`, false},
		{`{"status":"OK","last":1700000000,"last_sent":1700000000,"consecutive":1}`, false},
		{`{"status":"OK","last":1700000000,"last_sent":1700000000,"consecutive":3,"incident":"LOST"}`, false},
		{`{"status":"HUNG","last":1700000000,"last_sent":1700000000,"consecutive":3}`, false},
		{"{", false},
	} {
		if err := os.WriteFile(path, []byte(caseData.data), 0600); err != nil {
			t.Fatal(err)
		}
		if watchHealthy(path, now) != caseData.want {
			t.Fatalf("bad decision on %s", caseData.data)
		}
	}
}
