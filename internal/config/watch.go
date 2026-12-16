package config

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Watch calls fn each time the dashboard file at path is saved, with the
// parsed dashboard (nil and the error when it doesn't load or validate
// against cat)
// and the raw bytes. It watches the folder, because editors often save by
// writing a new file and renaming it over the old one. Saves are debounced.
// Stop the watch by calling the returned function.
func Watch(path string, cat Catalog, fn func(d *Dashboard, raw []byte, err error)) (stop func(), err error) {
	mustCatalog(cat, "Watch")
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	abs, _ := filepath.Abs(path)
	if err := w.Add(filepath.Dir(abs)); err != nil {
		w.Close()
		return nil, err
	}
	// kqueue (macOS, BSD) reports writes only on the file itself; re-added
	// after each save because a rename-save replaces the file.
	w.Add(abs)
	last, _ := os.ReadFile(abs) // before returning, so no save is missed
	done := make(chan struct{})
	go func() {
		var timer *time.Timer
		var mu sync.Mutex // fire runs on timer goroutines
		fire := func() {
			mu.Lock()
			defer mu.Unlock()
			w.Add(abs) // the file may have been replaced
			raw, err := os.ReadFile(abs)
			if err != nil || string(raw) == string(last) {
				return // gone mid-save, or unchanged
			}
			last = raw
			d, err := parse(raw, cat)
			if err != nil {
				fn(nil, raw, err)
				return
			}
			fn(d, raw, nil)
		}
		for {
			select {
			case <-done:
				return
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if filepath.Clean(ev.Name) != abs || ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) == 0 {
					continue
				}
				if ev.Op&(fsnotify.Create|fsnotify.Rename) != 0 {
					w.Remove(abs)
					w.Add(abs)
				}
				if timer != nil {
					timer.Stop()
				}
				timer = time.AfterFunc(120*time.Millisecond, fire)
			case <-w.Errors:
			}
		}
	}()
	return func() { close(done); w.Close() }, nil
}
