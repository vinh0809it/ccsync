# Changelog

## 0.4.1 — 2026-12-28

### Changed
- Uploads and downloads show how much has moved and how fast ("Uploading
  files — 36.1 MiB · 155 KiB/s"), so a big session on a slow connection no
  longer looks stuck. Pulling one session reports its download too.

### Fixed
- A connection to a git store that dies no longer leaves ccsync waiting
  forever at "Uploading" or "Downloading": an upload that sends nothing for
  a minute, or a download under 1 KB/s for a minute, fails with a clear
  error (a pull stops at once). The server may still take its time to
  accept a finished upload.

## 0.4.0 — 2026-12-18

### Added
- Auto-push (`ccsync autopush on`, or the **Auto-push** switch in the GUI):
  each session is pushed as it ends in Claude Code, through `SessionEnd` /
  `SessionStart` hooks ccsync adds to Claude Code's settings. It runs in the
  background with the passphrase saved in the keychain, never overwrites (a
  store copy that moved on is held back and shown), and retries what didn't
  get through — offline, or shut down right after — at the next session
  start or end. `ccsync autopush status` shows the last run.

### Changed
- The GUI's passphrase field is locked while the saved passphrase is used;
  untick **Remember** to type one.

### Fixed
- A session only opened and closed on one machine no longer shows as
  diverged once another machine continues it — it is just behind, and a
  pull updates it. Comparisons now count only the conversation, not the
  bookkeeping Claude Code records on opening (hook results, environment,
  `/exit`). Store copies pushed by earlier versions are compared the old
  way until pushed again, downloading the few that look diverged to check.

## 0.3.0 — 2026-12-09

### Added
- Hard sync (`ccsync mirror`, and **Overwrite store** / **Overwrite local**
  in the GUI): make the store match this machine, or this machine match the
  store, replacing the other side's copies even where they have messages
  the source lacks. It shows the plan first — what is replaced (and which
  of those lose messages), copied, and only on the other side. Into the
  store, sessions only there are deleted only if you ask (`--delete`);
  onto this machine, sessions the store lacks are moved to ccsync's trash
  (`~/.local/share/ccsync/trash/<time>/`), replaced copies kept as `.bak`
  files. Sessions open in Claude Code are always left alone.

## 0.2.0 — 2026-12-04

**Store format 2.** Stores made by ccsync 0.1 can't be read (set up a new
one); `ccsync migrate` and 0.1's single-store config are gone.

### Fixed
- The GUI and a CLI command running at once could corrupt a store's clone;
  every operation now holds a per-store lock across processes.
- The GUI token was in the URL handed to the browser (readable by other
  local users in the process list); the URL now carries a one-time code the
  page trades for the token. The GUI also checks the Host header and sends
  CSP and no-referrer headers.
- `pull --force` backed up only the transcript; the companion directory is
  kept too. Pull no longer replaces a session Claude Code is writing.
- One unreadable store copy aborted a whole push; it is now reported (and
  replaced with `--force`).
- Forgetting a store whose clone couldn't be removed left it registered.
- Long project paths sharing a 200-character prefix could be installed into
  the wrong project's folder.
- A push the remote rejected (network error, or another machine pushing
  first) left an unpushed commit in the local clone; the next push then
  reported the session "already up to date" and it never reached the
  remote. The clone is now reset to the remote before every operation, and
  losing a push race is retried automatically.
- A failed or interrupted run could leave the clone dirty or mid-rebase,
  making every later command fail until fixed by hand.
- Subagent transcripts, persisted tool results and other files in the
  session's companion directory (`<id>/`) were not synced.
- `cwd` fields pointing into project subdirectories kept the old path after
  a pull; references to persisted tool results ("Full output saved to: …")
  now point at the new location too.
- The session title was the first `/rename` instead of the latest.
- Project paths over 200 characters were installed into the wrong folder;
  symlinked project paths are now resolved like Claude Code does.
- `pull --force` overwrote a local session without a backup, and writes
  were not atomic. Identical re-pulls are now a no-op; a replaced local copy
  is kept as `<id>.jsonl.bak-<time>`.
- A global `commit.gpgsign` setting broke store commits.
- If the first push of `init` was rejected (e.g. bad credentials), re-running
  `init` reported success with nothing on the remote and the store stayed
  unusable.
- A pull into a subdirectory of the original project rewrote cwd twice.
- `init` now accepts a repo created with a README (the store is added on
  top) and a destination path that doesn't exist yet is resolved through
  symlinked parents, like Claude Code does.
- Git line-ending conversion (`core.autocrlf`) can no longer touch store blobs.
- The GUI could run two git operations on the store at once.

### Changed
- A git store's clone holds only the sessions' metadata: setting up a
  machine, opening the GUI, listing the store, sync status and previews
  download no session data (a real 630 MB store sets up in 4 s instead of
  2.5 min). A session's data is downloaded when it is pulled — one fetch
  for all sessions of a pull — or when a push has to compare against a
  copy pushed by an older version. Clones made by older versions switch
  over on their next sync.
- Pushes record in the metadata what the session holds (its entries) and
  a preview of its last messages; a push also adds them to in-sync copies
  pushed by older versions, without re-uploading those. Until then such
  copies show "?" rather than being downloaded to compare.
- "Active" means the transcript itself changed in the last 30 s; files a
  pull writes no longer make every pulled session look active, and pulled
  companion files keep their original times.
- The pull dialog groups sessions by destination folder, with a count of
  new ones, ones already here and folders still to create, and folder
  mappings in a compact row with a button.
- Pushing a session the store already has in sync no longer packs or
  encrypts it (the fingerprint recorded at push tells).
- Listing local sessions reads a big transcript only at both ends (its
  first lines and the last megabyte) instead of all of it: 45 real
  sessions (1.1 GB) list in 0.18 s instead of 0.8 s.
- Redesigned GUI: start screens with a brand panel beside the store
  picker, stores and store kinds picked from cards, errors next to the
  form, passphrases that can be revealed; a light and a dark theme (the
  system's by default). The store's location sits in the store list with
  Copy and Open (its web page or folder). Loading states while a project
  or the store loads; long store names no longer break the header.
- Switch store answers at once: it shows that it's working and stops a
  running sync-status check instead of waiting for it.
- Unlocking derives the passphrase key once; sessions are encrypted to a
  random store key. Listing 100 sessions no longer takes ~1 minute.
- Sessions are gzipped before encryption (a real 38 MB project stored as
  8 MB).
- One unreadable store entry no longer hides all the others.
- Bundles may carry entries a newer ccsync adds; older versions skip them.
- Git runs with `LC_ALL=C`, and never prompts for credentials from the GUI.
- Building needs Go 1.27.4 or later (`go install` fetches it automatically).
- Module path is `github.com/vinh0809it/ccsync` (`go install` works).
- The GUI API accepts only the intended HTTP method per endpoint.

### Added
- Remember a store's passphrase in the system keychain (macOS Keychain,
  Windows Credential Manager, Secret Service on Linux): a checkbox when
  adding or unlocking a store in the GUI, or `ccsync store remember` /
  `unremember`. The GUI then opens the store at start without asking, and
  commands stop prompting.
- Ticking a session in one GUI list points at the same session in the
  other: it is scrolled into view and outlined, switching the local list
  to All projects when it is in another project. A toast says when the
  other side has no copy, or when a search or filter hides it.
- Pick the GitHub account a store uses, among those the GitHub CLI is
  logged in to: when setting it up (GUI, or `init --account`) and when
  unlocking it. git then signs in to github.com as that account (its
  token comes from gh and is never written); other hosts never see it.
- Session details in the GUI: an info button on every session shows its
  id, project, host, dates and resume command, with a preview of its last
  messages (decrypted for a store copy). Status badges are one word, and
  hovering a cut-off name shows it in full.
- `ccsync compact --yes` (and a button in the GUI) replaces a git store's
  history with a single commit of its current sessions, freeing the space
  that replaced and deleted versions take. A push it hasn't seen is never
  overwritten; other machines follow the new history by themselves. The
  GUI's confirmation shows the history's current size.
- Sync status in the GUI: every session on this machine shows whether it
  is synced, newer here, newer in the store, diverged or not pushed yet,
  with a count of the ones to act on; store sessions not on this machine
  are marked too. Pushes record a fingerprint of the
  session's entries, so in-sync copies are recognized without decrypting.
- Progress for push and pull. A push runs in two steps, each counted:
  encrypting every session, then uploading them (git's file count), at
  most 5 commits per git push; the GUI shows the step and count, the CLI keeps a status line on
  the terminal.
- The GUI shows what it is doing (deleting, compacting, syncing,
  reading sessions) in the app bar with the current step, and holds the
  other actions until it is done; sessions being deleted are greyed out.
- Delete several store sessions at once in the GUI; the "not on this machine" count
  filters the store list to those, e.g. to delete sessions removed here.
- Pull many sessions at once: `pull --all` / `pull <id>...` and **Pull
  selected** in the GUI, each to its original project path moved by folder
  mappings (`--map FROM=TO`; the GUI proposes one when the home directory
  differs and previews every destination). Failures are listed without
  stopping the rest; `--dry-run` shows the plan.
- Synced-folder stores (`init --folder`, or "Synced folder" in the GUI): keep
  the store in a folder that Dropbox, iCloud Drive, Google Drive, OneDrive or
  Syncthing syncs — no git needed.
- `init --github NAME` (GUI: "New private GitHub repo") creates a private
  repo through the GitHub CLI; git then uses the `gh` login. Public GitHub
  repos are refused unless `--allow-public`.
- Several stores per machine, each with its own name, repo and passphrase:
  `init --name`, `store list|use|forget`, `--store NAME` (or
  `$CCSYNC_STORE`); the GUI picks, adds and switches stores. `store forget`
  (GUI: "Forgot the passphrase?") removes a store from this machine only, the
  way out of a lost passphrase.
- Push and pull are fast-forward only: by comparing message ids (and renames), an outdated
  copy can no longer overwrite a newer one, and a session continued on two
  machines is reported instead of silently losing one side. `--force`
  overrides (pull keeps a backup; push leaves the old copy in git history).
- Encrypted bundles are split into 45 MB files, so sessions of any size fit
  git hosts' file limits (GitHub refuses files over 100 MB). Bundling and
  encryption stream, keeping memory near 3× the session size.
- A pulled session keeps its original modification time.
- Active sessions met during a push are skipped and reported instead of
  aborting the whole push.
- `ccsync push --all-projects`, and "All projects" in the GUI. Sessions are
  encrypted one at a time, so memory stays bounded however many are
  pushed; a large push becomes several commits of about 64 MB.
- Native-window apps for Windows, macOS (.app) and Linux (with an installer),
  built by the release workflow. `ccsync` with no arguments opens the GUI, so
  every download works on double-click.
- `ccsync rm` (and a Delete button in the GUI) to remove sessions from the store.
- `push --include-active`; `--force` now only ever means "overwrite".
- `ccsync version`.
- CI (gofmt, vet, race tests, govulncheck) and tagged releases with checksums.

## 0.1.0

First release.
