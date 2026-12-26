package pocket

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/update"
)

// updates finds and downloads new versions of the app from GitHub.
type updates struct {
	mu    sync.Mutex // one at a time
	found atomic.Pointer[update.Release]
	got   atomic.Int64 // downloaded so far
}

// Update is what the pages show about a new version.
type Update struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	Size    int64  `json:"size"`
	Got     int64  `json:"got"`
}

func (u *updates) state() *Update {
	r := u.found.Load()
	if r == nil {
		return nil
	}
	return &Update{Version: r.Version, Notes: r.Notes, Size: r.Size(), Got: u.got.Load()}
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
	u.mu.Lock()
	defer u.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	r, err := update.CheckPhone(ctx, current)
	if err != nil {
		return nil, explainUpdate(err)
	}
	u.got.Store(0)
	u.found.Store(r)
	return u.state(), nil
}

// fetch downloads the version that was found and returns the path of its file.
func (u *updates) fetch(ctx context.Context, dir string) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	r := u.found.Load()
	if r == nil {
		return "", bad("update_none")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	u.got.Store(0)
	r.Got = func(n int) { u.got.Add(int64(n)) }
	path, err := r.Download(ctx, filepath.Join(dir, "update"))
	if err != nil {
		return "", explainUpdate(err)
	}
	return path, nil
}
