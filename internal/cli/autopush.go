package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/vinh0809it/ccsync/internal/app"
)

// autopush turns pushing sessions as they end in Claude Code on or off, or
// shows what it last did.
func (c *cli) autopush(args []string) error {
	if len(args) == 0 || len(args) > 2 {
		return fmt.Errorf("%w: say on, off or status", errUsage)
	}
	name := c.store
	if len(args) == 2 {
		name = args[1]
	}
	switch args[0] {
	case "on", "off":
		on := args[0] == "on"
		if err := c.stores().SetAutoPush(name, on, app.Executable()); err != nil {
			return err
		}
		if on {
			fmt.Fprintln(c.out, "Auto-push is on: sessions are pushed as they end in Claude Code (for sessions already open, restart Claude Code to be sure).")
		} else {
			fmt.Fprintln(c.out, "Auto-push is off.")
		}
		return nil
	case "status":
		stores, err := app.AutoPushStores()
		if err != nil {
			return err
		}
		if len(stores) == 0 {
			fmt.Fprintln(c.out, "Auto-push is off for every store.")
		}
		for _, e := range stores {
			fmt.Fprintf(c.out, "Auto-push is on for %s.\n", e.Name)
		}
		if n, _ := app.Queued(); n > 0 {
			fmt.Fprintf(c.out, "%d session(s) waiting to be pushed.\n", n)
		}
		last, err := app.LastAutoPush()
		if err != nil || last == nil {
			return err
		}
		fmt.Fprintf(c.out, "Last run %s: %s\n", last.At.Local().Format(time.DateTime), summarizeAutoPush(last))
		for _, h := range last.Held {
			fmt.Fprintf(c.out, "  held back (%s, store %s): %s  %s\n", h.Relation, h.Store, h.ID, h.Title)
		}
		for _, e := range last.Errors {
			fmt.Fprintf(c.out, "  error: %s\n", e)
		}
		return nil
	}
	return fmt.Errorf("%w: say on, off or status", errUsage)
}

func summarizeAutoPush(r *app.AutoPushResult) string {
	parts := []string{fmt.Sprintf("%d pushed", len(r.Pushed))}
	if r.Unchanged > 0 {
		parts = append(parts, fmt.Sprintf("%d already in the store", r.Unchanged))
	}
	if len(r.Held) > 0 {
		parts = append(parts, fmt.Sprintf("%d held back", len(r.Held)))
	}
	if len(r.Errors) > 0 {
		parts = append(parts, fmt.Sprintf("%d error(s)", len(r.Errors)))
	}
	return strings.Join(parts, ", ")
}

// hook is what Claude Code's hooks run (see claudehooks). It never fails
// Claude Code: problems go to stderr, which Claude Code only shows in its
// debug output, and nothing goes to stdout, which a SessionStart hook would
// add to the conversation.
func (c *cli) hook(args []string, in io.Reader) int {
	if len(args) != 1 {
		fmt.Fprintln(c.err, "usage: ccsync hook session-end | session-start | run")
		return exitUsage
	}
	err := c.runHook(args[0], in)
	if err != nil {
		fmt.Fprintln(c.err, "ccsync:", err)
	}
	if args[0] == "run" && err != nil {
		return exitError
	}
	return exitOK
}

func (c *cli) runHook(event string, in io.Reader) error {
	switch event {
	case "run":
		_, err := c.stores().RunAutoPush()
		return err
	case "session-end", "session-start":
	default:
		return fmt.Errorf("unknown hook %q", event)
	}
	stores, err := app.AutoPushStores()
	if err != nil || len(stores) == 0 {
		return err
	}
	if event == "session-end" {
		var input struct {
			SessionID      string `json:"session_id"`
			TranscriptPath string `json:"transcript_path"`
		}
		if err := json.NewDecoder(io.LimitReader(in, 1<<20)).Decode(&input); err != nil {
			return fmt.Errorf("reading the hook's input: %w", err)
		}
		if err := app.Enqueue(input.SessionID, input.TranscriptPath); err != nil {
			return err
		}
	} else if n, err := app.Queued(); err != nil || n == 0 {
		return err // nothing left over from earlier
	}
	return startWorker()
}

// startWorker starts the auto-push worker in the background; tests replace
// it.
var startWorker = func() error { return app.StartAutoPush(app.Executable()) }
