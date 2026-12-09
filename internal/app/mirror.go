package app

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/vinh0809it/ccsync/internal/session"
	"github.com/vinh0809it/ccsync/internal/store"
)

// Mirroring makes one side match the other ("hard sync"): this machine's
// sessions into the store, or the store's onto this machine. Unlike Push
// and Pull, the source side wins even where the other copy has messages
// it lacks. Sessions open in Claude Code are always left alone.

// MirrorItem is a session in a MirrorPlan.
type MirrorItem struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Project string `json:"project"`
	// Relation of the local copy to the store copy, for an update:
	// "ahead", "behind", "diverged" or "unknown".
	Relation string `json:"relation,omitempty"`
}

// MirrorPlan is what mirroring one way would do.
type MirrorPlan struct {
	ToStore bool `json:"toStore"`
	// Update: on both sides, different — the target copy is replaced.
	Update []MirrorItem `json:"update"`
	// New: only on the source side — copied over.
	New []MirrorItem `json:"new"`
	// Extra: only on the target side. Into the store they may be deleted
	// from it; onto this machine they are moved to ccsync's trash.
	Extra []MirrorItem `json:"extra"`
	// Active: open in Claude Code (written in the last ActiveGrace) — left
	// alone on both sides.
	Active []MirrorItem `json:"active"`
	// Same: already in sync.
	Same int `json:"same"`
	// Unreadable: store entries that can't be read; never touched.
	Unreadable int `json:"unreadable"`
}

// PlanMirror works out what mirroring would do, from this machine's
// sessions locals (all of them) and the store's metadata; nothing is
// downloaded or changed. Copies that can't be compared count as updates:
// mirroring replaces them only if they differ.
func (c *Client) PlanMirror(ctx context.Context, locals []session.Session, toStore bool) (MirrorPlan, error) {
	plan := MirrorPlan{ToStore: toStore, Update: []MirrorItem{}, New: []MirrorItem{}, Extra: []MirrorItem{}, Active: []MirrorItem{}}
	metas, unreadable, err := c.List()
	if err != nil {
		return plan, err
	}
	plan.Unreadable = len(unreadable)
	rels, err := c.Status(ctx, locals)
	if err != nil {
		return plan, err
	}
	inStore := make(map[string]bool, len(metas))
	for _, m := range metas {
		inStore[m.SessionID] = true
	}
	here := make(map[string]bool, len(locals))
	for _, s := range locals {
		here[s.ID] = true
		item := MirrorItem{ID: s.ID, Title: s.Title, Project: s.Cwd}
		rel, both := rels[s.ID]
		switch {
		case both && rel == session.Same:
			plan.Same++
		case IsActive(s):
			plan.Active = append(plan.Active, item)
		case both:
			item.Relation = rel.String()
			plan.Update = append(plan.Update, item)
		case inStore[s.ID]: // in the store, but not compared (cancelled)
			item.Relation = session.Unknown.String()
			plan.Update = append(plan.Update, item)
		case toStore:
			plan.New = append(plan.New, item)
		default:
			plan.Extra = append(plan.Extra, item)
		}
	}
	for _, m := range metas {
		if here[m.SessionID] {
			continue
		}
		item := MirrorItem{ID: m.SessionID, Title: m.Title, Project: m.OriginalCwd}
		if toStore {
			plan.Extra = append(plan.Extra, item)
		} else {
			plan.New = append(plan.New, item)
		}
	}
	return plan, nil
}

// MirrorToStoreResult reports what MirrorToStore did.
type MirrorToStoreResult struct {
	PushResult
	Removed []store.Meta
}

// MirrorToStore pushes sessions, replacing their store copies whatever
// those hold, then deletes the store sessions remove (ids). In a git
// store, replaced and deleted versions stay in the history until Compact.
func (c *Client) MirrorToStore(sessions []session.Session, remove []string) (res MirrorToStoreResult, err error) {
	err = c.locked(func() error {
		if len(sessions) > 0 {
			if res.PushResult, err = c.push(sessions, "", PushOptions{Overwrite: true}); err != nil {
				return err
			}
		}
		if len(remove) > 0 {
			c.progress("Deleting", 0, 0)
			if res.Removed, err = c.remove(remove); err != nil {
				return err
			}
		}
		return nil
	})
	return res, err
}

// MirrorFromStoreResult reports what MirrorFromStore did.
type MirrorFromStoreResult struct {
	PullManyResult
	Trashed     []string      // ids moved to Trash
	TrashFailed []PullFailure // local sessions left in place
	Trash       string        // the folder they went to
}

// MirrorFromStore pulls store sessions ids, replacing local copies
// whatever they hold (a replaced copy is kept as .bak files, as for a
// forced Pull). A session this machine has (in locals) is replaced where
// it is; any other goes to its original project path moved by m. Then it
// moves the local sessions trash out of Claude Code's reach into ccsync's
// trash, a new folder per run. Sessions Claude Code is writing are left
// alone.
func (c *Client) MirrorFromStore(ids []string, m PathMap, locals, trash []session.Session) (res MirrorFromStoreResult, err error) {
	inPlace := map[string]string{}
	for _, s := range locals {
		if s.Cwd != "" {
			inPlace[s.ID] = s.Cwd
		}
	}
	err = c.locked(func() error {
		if len(ids) > 0 {
			if res.PullManyResult, err = c.pullMany(ids, m, true, true, inPlace); err != nil {
				return err
			}
		}
		if len(trash) == 0 {
			return nil
		}
		root, err := store.TrashDir()
		if err != nil {
			return err
		}
		res.Trash = filepath.Join(root, time.Now().Format("2006-01-02_15-04-05"))
		for i, s := range trash {
			c.progress("Moving to the trash", i, len(trash))
			fresh, err := session.Load(s.File) // it may have changed since the plan
			switch {
			case err != nil && fresh.Mtime.IsZero(): // gone or unreadable; a parse problem alone is fine
			case IsActive(fresh):
				err = fmt.Errorf("open in Claude Code")
			default:
				_, err = session.MoveToTrash(fresh, res.Trash)
			}
			if err != nil {
				res.TrashFailed = append(res.TrashFailed, PullFailure{ID: s.ID, Title: s.Title, Err: err})
				continue
			}
			res.Trashed = append(res.Trashed, s.ID)
		}
		return nil
	})
	return res, err
}
