package watch

import (
	"context"
	"encoding/json"
	"os/exec"
	"time"
)

// Starts returns the latest time at which the system began or ended a run,
// going by its journal. A clock that is wrong at the start is mostly put right
// a few seconds later, before anybody logs in.
func Starts() time.Time {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "journalctl", "--list-boots", "-q", "-o", "json").Output()
	return latestStart(out)
}

func latestStart(out []byte) (latest time.Time) {
	var runs []struct {
		First int64 `json:"first_entry"` // in microseconds
		Last  int64 `json:"last_entry"`
	}
	json.Unmarshal(out, &runs) // an older journalctl writes a table
	for _, r := range runs {
		if t := time.UnixMicro(max(r.First, r.Last)); t.After(latest) {
			latest = t
		}
	}
	return latest
}
