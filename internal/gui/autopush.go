package gui

import (
	"net/http"

	"github.com/vinh0809it/ccsync/internal/app"
)

// handleAutoPush turns auto-push on or off for the open store.
func (s *Server) handleAutoPush(w http.ResponseWriter, r *http.Request) {
	if s.client == nil {
		fail(w, http.StatusForbidden, errLocked)
		return
	}
	var req struct {
		On         bool   `json:"on"`
		Passphrase string `json:"passphrase"` // set: save it first (checked)
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if req.Passphrase != "" {
		if err := s.client.CheckPassphrase(req.Passphrase); err != nil {
			fail(w, http.StatusForbidden, err)
			return
		}
		if err := s.stores.Remember(s.client.Entry.Name, req.Passphrase, true); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
	}
	if err := s.stores.SetAutoPush(s.client.Entry.Name, req.On, app.Executable()); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.client.Entry.AutoPush = req.On
	ok(w, autoPushState())
}

// autoPushState is what the GUI shows of auto-push: how many sessions wait,
// and what the last run did.
func autoPushState() map[string]any {
	queued, _ := app.Queued()
	last, _ := app.LastAutoPush()
	return map[string]any{"queued": queued, "last": last}
}

// resumeAutoPush starts a worker for sessions an earlier one didn't finish
// (the machine shut down, say).
func resumeAutoPush() {
	if stores, err := app.AutoPushStores(); err != nil || len(stores) == 0 {
		return
	}
	if n, err := app.Queued(); err == nil && n > 0 {
		_ = app.StartAutoPush(app.Executable())
	}
}
