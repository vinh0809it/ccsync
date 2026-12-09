package cli

import (
	"context"
	"flag"
	"fmt"

	"github.com/vinh0809it/ccsync/internal/app"
	"github.com/vinh0809it/ccsync/internal/session"
)

// mirror makes the store match this machine, or this machine match the
// store ("hard sync"). Without --yes it only shows the plan.
func (c *cli) mirror(args []string) error {
	fs := flag.NewFlagSet("mirror", flag.ContinueOnError)
	toStore := fs.Bool("to-store", false, "make the store match this machine")
	fromStore := fs.Bool("from-store", false, "make this machine match the store")
	del := fs.Bool("delete", false, "with --to-store: also delete store sessions this machine doesn't have")
	var maps mapFlags
	fs.Var(&maps, "map", "with --from-store: move projects, FROM=TO (repeatable)")
	yes := fs.Bool("yes", false, "go ahead (without it, only the plan is shown)")
	if err := c.parseFlags(fs, args, "map"); err != nil {
		return err
	}
	if *toStore == *fromStore || fs.NArg() > 0 || (*del && !*toStore) || (len(maps) > 0 && !*fromStore) {
		return fmt.Errorf("%w: use exactly one of --to-store [--delete] or --from-store [--map FROM=TO]", errUsage)
	}
	client, err := c.unlock()
	if err != nil {
		return err
	}
	locals, err := session.ListAll()
	if err != nil {
		return err
	}
	plan, err := client.PlanMirror(context.Background(), locals, *toStore)
	if err != nil {
		return err
	}
	c.printMirrorPlan(plan, *del)
	if len(plan.Update)+len(plan.New) == 0 && (len(plan.Extra) == 0 || (*toStore && !*del)) {
		fmt.Fprintln(c.out, "Nothing to do.")
		return nil
	}
	if !*yes {
		return fmt.Errorf("%w: run again with --yes to go ahead", errUsage)
	}
	byID := map[string]session.Session{}
	for _, s := range locals {
		byID[s.ID] = s
	}
	if *toStore {
		var push []session.Session
		for _, it := range append(plan.Update, plan.New...) {
			push = append(push, byID[it.ID])
		}
		var remove []string
		if *del {
			for _, it := range plan.Extra {
				remove = append(remove, it.ID)
			}
		}
		res, err := client.MirrorToStore(push, remove)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.out, "Pushed %d, unchanged %d, deleted %d from the store.\n", len(res.Pushed), len(res.Skipped), len(res.Removed))
		for _, s := range res.Active {
			fmt.Fprintf(c.out, "  left alone (open in Claude Code): %s %s\n", s.ID, title(s.Title))
		}
		return nil
	}
	var pull []string
	for _, it := range append(plan.Update, plan.New...) {
		pull = append(pull, it.ID)
	}
	var trash []session.Session
	for _, it := range plan.Extra {
		trash = append(trash, byID[it.ID])
	}
	res, err := client.MirrorFromStore(pull, app.PathMap(maps), locals, trash)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Pulled %d, unchanged %d.\n", len(res.Pulled), len(res.Unchanged))
	for _, f := range append(res.Failed, res.TrashFailed...) {
		fmt.Fprintf(c.out, "  not done: %s %s — %v\n", f.ID, title(f.Title), f.Err)
	}
	if len(res.Trashed) > 0 {
		fmt.Fprintf(c.out, "Moved %d session(s) the store doesn't have to %s (move them back to restore them).\n", len(res.Trashed), res.Trash)
	}
	if n := len(res.Failed) + len(res.TrashFailed); n > 0 {
		return fmt.Errorf("%d session(s) not done", n)
	}
	return nil
}

func (c *cli) printMirrorPlan(p app.MirrorPlan, del bool) {
	other := "on this machine"
	if p.ToStore {
		other = "in the store"
	}
	list := func(head string, items []app.MirrorItem) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(c.out, "%s (%d):\n", head, len(items))
		for _, it := range items {
			note := ""
			switch {
			case it.Relation == "unknown":
				note = "  (can't compare; replaced if different)"
			case (it.Relation == "behind") == p.ToStore || it.Relation == "diverged":
				note = "  (" + other + " has messages that will be lost)"
			}
			fmt.Fprintf(c.out, "  %s  %s%s\n", it.ID, title(it.Title), note)
		}
	}
	if p.ToStore {
		list("Replace "+other, p.Update)
		list("Copy to the store", p.New)
		if del {
			list("Delete from the store", p.Extra)
		} else {
			list("Only in the store, kept (--delete deletes them)", p.Extra)
		}
	} else {
		list("Replace "+other+" (kept as .bak files)", p.Update)
		list("Copy to this machine", p.New)
		list("Move to ccsync's trash (not in the store)", p.Extra)
	}
	list("Left alone: open in Claude Code", p.Active)
	fmt.Fprintf(c.out, "Already in sync: %d.\n", p.Same)
}
