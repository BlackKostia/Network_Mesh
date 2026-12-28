package watch

import (
	"testing"
	"time"
)

func TestLatestStart(t *testing.T) {
	// The clock was two hours ahead when the last run began.
	out := `[{"index":-1,"boot_id":"a","first_entry":1700000000000000,"last_entry":1700003600000000},{"index":0,"boot_id":"b","first_entry":1700011000000000,"last_entry":1700003900000000}]`
	if got := latestStart([]byte(out)); !got.Equal(time.Unix(1700011000, 0)) {
		t.Error(got)
	}
	for _, out := range []string{"", "[]", " 0 abc Mon 2026-12-28 19:00:00 EET"} {
		if got := latestStart([]byte(out)); !got.IsZero() {
			t.Errorf("%q: %v", out, got)
		}
	}
}
