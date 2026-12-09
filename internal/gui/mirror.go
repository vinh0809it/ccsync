package gui

import (
	"fmt"
	"net/http"
	"os"

	"github.com/vinh0809it/ccsync/internal/app"
	"github.com/vinh0809it/ccsync/internal/session"
)

// handleMirrorPlan shows what making one side match the other would do.
func (s *Server) handleMirrorPlan(w http.ResponseWriter, r *http.Request) {
	if s.client == nil {
		fail(w, http.StatusForbidden, errLocked)
		return
	}
	var req struct {
		ToStore bool `json:"toStore"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	locals, err := session.ListAll()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	plan, err := s.client.PlanMirror(r.Context(), locals, req.ToStore)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	// Onto this machine: suggest a folder mapping, as Pull selected does.
	suggest := app.PathMap{}
	if !req.ToStore {
		var cwds []string
		for _, it := range append(plan.Update, plan.New...) {
			cwds = append(cwds, it.Project)
		}
		if m := app.SuggestPathMap(cwds); m != nil {
			suggest = m
		}
	}
	home, _ := os.UserHomeDir()
	ok(w, map[string]any{"plan": plan, "suggest": suggest, "home": home})
}

// handleMirror makes one side match the other: copy holds the sessions to
// copy or replace (local ids into the store, store ids onto this machine),
// extra the sessions only on the target side to delete from the store or
// move to ccsync's trash.
func (s *Server) handleMirror(w http.ResponseWriter, r *http.Request) {
	if s.client == nil {
		fail(w, http.StatusForbidden, errLocked)
		return
	}
	var req struct {
		ToStore bool        `json:"toStore"`
		Copy    []string    `json:"copy"`
		Extra   []string    `json:"extra"`
		Map     app.PathMap `json:"map"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	for _, id := range append(append([]string{}, req.Copy...), req.Extra...) {
		if !session.ValidID(id) || len(id) < 32 {
			fail(w, http.StatusBadRequest, fmt.Errorf("invalid session id %q", id))
			return
		}
	}
	if err := (&pullManyRequest{Map: req.Map}).validate(); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	locals, err := session.ListAll()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	byID := map[string]session.Session{}
	for _, l := range locals {
		byID[l.ID] = l
	}
	pick := func(ids []string) ([]session.Session, error) {
		var out []session.Session
		for _, id := range ids {
			l, found := byID[id]
			if !found {
				return nil, fmt.Errorf("no local session %s", id)
			}
			out = append(out, l)
		}
		return out, nil
	}
	type failure struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Error string `json:"error"`
	}
	failures := func(fs []app.PullFailure) []failure {
		out := make([]failure, 0, len(fs))
		for _, f := range fs {
			out = append(out, failure{f.ID, f.Title, f.Err.Error()})
		}
		return out
	}

	if req.ToStore {
		push, err := pick(req.Copy)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		res, err := s.client.MirrorToStore(push, req.Extra)
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		ok(w, map[string]any{"pushed": len(res.Pushed), "unchanged": len(res.Skipped),
			"removed": len(res.Removed), "active": len(res.Active)})
		return
	}
	trash, err := pick(req.Extra)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	res, err := s.client.MirrorFromStore(req.Copy, req.Map, locals, trash)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	ok(w, map[string]any{"pulled": len(res.Pulled), "unchanged": len(res.Unchanged),
		"failed": failures(append(res.Failed, res.TrashFailed...)), "trashed": len(res.Trashed), "trash": res.Trash})
}
