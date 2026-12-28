package pocket

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/update"
)

// updates finds new versions of the app from GitHub.
type updates struct {
	found atomic.Pointer[update.Release]
}

// Update is what the pages show about a new version.
type Update struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	Size    int64  `json:"size"`
	URL     string `json:"url"`
}

func (u *updates) state() *Update {
	r := u.found.Load()
	if r == nil {
		return nil
	}
	return &Update{Version: r.Version, Notes: r.Notes, Size: r.Size(), URL: r.URL()}
}

func explainUpdate(err error) error {
	var c *config.Error
	if errors.As(err, &c) {
		return &Error{c.Code, c.Detail}
	}
	return &Error{"update_net", err.Error()}
}

// check looks for a version after current.
func (u *updates) check(ctx context.Context, current string) (*Update, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	r, err := update.CheckPhone(ctx, current)
	if err != nil {
		return nil, explainUpdate(err)
	}
	u.found.Store(r)
	return u.state(), nil
}
