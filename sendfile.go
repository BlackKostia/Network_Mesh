//go:build !headless

package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"network-mesh/internal/api"
	"network-mesh/internal/config"
)

// sendFiles lets the user choose files. They go to the engine as a stream,
// because it may run under another account that cannot read them.
func (w *window) sendFiles(in api.SendFiles) (id string, n int, err error) {
	if in.Via != "" {
		path, err := runtime.OpenFileDialog(w.ctx, runtime.OpenDialogOptions{})
		if err != nil || path == "" {
			return "", 0, err
		}
		q := url.Values{"via": {in.Via}, "expires": {in.Expires.Format("2006-01-02T15:04:05Z07:00")}}
		if in.Once {
			q.Set("once", "true")
		}
		var out struct {
			ID string `json:"id"`
		}
		err = w.upload("file/link", q, path, &out)
		return out.ID, 1, err
	}
	paths, err := runtime.OpenMultipleFilesDialog(w.ctx, runtime.OpenDialogOptions{})
	if err != nil {
		return "", 0, err
	}
	// The page shows how far they are and what went wrong.
	go func() {
		for _, p := range paths {
			err := w.upload("file/send", url.Values{"net": {in.Net}, "host": {in.Host}}, p, nil)
			if err == nil {
				continue
			}
			e := map[string]string{"error": err.Error()}
			if ce := (*config.Error)(nil); errors.As(err, &ce) {
				e["code"], e["detail"] = ce.Code, ce.Detail
			}
			if name, err := json.Marshal(filepath.Base(p)); err == nil {
				if b, err := json.Marshal(e); err == nil {
					runtime.WindowExecJS(w.ctx, fmt.Sprintf("fileFailed(%s, %s)", name, b))
				}
			}
		}
	}()
	return "", len(paths), nil
}

func (w *window) upload(to string, q url.Values, path string, out any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return err
	}
	if !i.Mode().IsRegular() {
		return errors.New(path + ": not a file")
	}
	q.Set("name", filepath.Base(path))
	req, err := http.NewRequest("POST", "http://engine/api/"+to+"?"+q.Encode(), f)
	if err != nil {
		return err
	}
	req.ContentLength = i.Size()
	rec := &recorder{header: http.Header{}}
	w.serveEngine(rec, req)
	if cmp.Or(rec.code, http.StatusOK) != http.StatusOK {
		var e struct{ Error, Code, Detail string }
		if json.Unmarshal(rec.body.Bytes(), &e) == nil && e.Code != "" {
			return &config.Error{Code: e.Code, Detail: e.Detail}
		}
		return errors.New(cmp.Or(e.Error, rec.body.String()))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(rec.body.Bytes(), out)
}

// openFolder shows a folder in the system's file manager.
func openFolder(path string) error {
	if i, err := os.Stat(path); err != nil {
		return err
	} else if !i.IsDir() {
		return errors.New(path + ": not a folder") // never start a file
	}
	name := map[string]string{"windows": "explorer", "darwin": "open"}[goruntime.GOOS]
	c := exec.Command(cmp.Or(name, "xdg-open"), path)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}
