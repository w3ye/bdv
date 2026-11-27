# bdv

`bdv` is a standalone terminal viewer for [Beads (`bd`)](https://github.com/gastownhall/beads) projects. It displays the full issue hierarchy, renders issue descriptions as Markdown, and opens your own editor for title/description changes. It is not a `bd` plugin and does not modify Beads storage directly: it runs the installed `bd` CLI in the selected project. The CLI contract has been validated against **bd 1.3.0**; other versions are not verified and must support the same JSON commands and flags.

## Install and launch

This checkout has **no configured remote release source**. The local release channel is the user-owned directory `${XDG_DATA_HOME:-$HOME/.local/share}/bdv-releases`, separate from the installed payload. From this checkout, with Go **1.24.2 or newer** and `shasum` or `sha256sum` installed:

```sh
./install.sh                  # build, publish locally, verify, and install
export PATH="$HOME/.local/bin:$PATH"
bdv --help
bdv /path/to/project

# After changing the source, advance the local release without reinstalling:
./install.sh --publish
bdv /path/to/project          # checks the new local release and updates
```

`./install.sh --install` installs an **existing** locally published release without building; it fails if no verified release exists. `BDV_RELEASE_DIR` may select another **absolute**, user-owned local release directory on publish/install; the chosen path is saved at installation, so later launches consult that same directory without needing the variable. The launcher is `$HOME/.local/bin/bdv` (`BDV_BIN_DIR` changes its installation location); immutable binaries and the current verified version live in `${XDG_DATA_HOME:-$HOME/.local/share}/bdv`. Set `HOME`, `XDG_DATA_HOME`, and `BDV_BIN_DIR` to absolute paths, and keep `XDG_DATA_HOME` consistent across launches. Installation and publishing need no root privileges. The installed app still needs `bd` on `PATH` and an initialized Beads project.

The publisher builds a native executable for the current macOS/Linux ARM64/AMD64 platform, hashes it with SHA-256, stores it under an immutable hash-derived filename, and atomically publishes `latest.txt` **after** the artifact. The manifest consists of `bdv-release-v1`, then the 64-character binary digest as its immutable version, then `platform artifact-name sha256` on the third line. It is a locally controlled version pointer: **“latest” means the last successfully published build in that directory, not the newest internet or upstream release.** The checksum detects accidental corruption or mismatched artifacts, but the manifest and binary share one user-owned trust domain; it does not independently authenticate a publisher. Do not point `BDV_RELEASE_DIR` at an untrusted writer or treat arbitrary local downloads as verified releases.

The launcher checks its configured local release on **every invocation**, locks concurrent updates, checks the SHA-256 before atomically changing the pointer to a separate content-addressed executable, and runs that binary once with original arguments and working directory. An unchanged version is never rewritten. If the release directory, manifest, or artifact is missing or corrupt, it warns and runs the last verified cached binary; with no verified cache it fails without executing unverified bytes. A failed publish cannot change the old latest pointer or installed payload. An interrupted updater may leave `.update-lock` (or `.publish-lock` for publishing); remove a stale lock only when no corresponding process is active. There is no internet check or background auto-build: run `./install.sh --publish` to make changed source available to later launches.

For source development you need Go **1.24.2 or newer** (see [`go.mod`](go.mod)), `bd` on `PATH`, and an initialized Beads project. From this repository:

```sh
go run ./cmd/bdv --help
go build -o ./bdv ./cmd/bdv
./bdv /path/to/project
```

`go install ./cmd/bdv` installs a direct binary rather than the auto-updating launcher. Without an argument, `bdv` uses the current working directory; `cd /path/to/project && bdv` is equivalent. A directory inside a Beads project is also valid if `bd where` finds that project. `bdv` runs `bd -C <selected-directory> --sandbox` for project-scoped commands and `--readonly` for reads. An empty project is fine: press `n` to create an issue. `bdv --help` prints a short usage summary; it does not enter the TUI.

Use a UTF-8 interactive terminal with color and an installed **Nerd Font** selected in your terminal's font settings. Status icons use Nerd Font glyphs (open, in progress, blocked, closed, deferred, and unknown); without the font they may appear as squares, but the issue ID, priority, title and Details status remain available. Truecolor improves type-color fidelity. There is no bundled font or graphical font check. The UI uses the alternate screen, accepts keyboard input and optionally mouse-motion events, and reflows on terminal resize. At widths below 52 columns the Details panel is hidden; widen the terminal to see it. Run it directly in an interactive terminal rather than piping output.

## Reading issues

The left **Issues** panel initially shows the complete trees of issues whose highest parent (the tree root) has raw status `open`, regardless of issue type: every descendant at every depth is included, even closed, blocked, deferred or in-progress ones, and an open standalone issue is its own tree. Trees whose root is not open are absent entirely, even if they contain open descendants. Its heading names the active filter and number of included issues. Press `f` then `o` for the **open** view: any issue with raw status `open` qualifies its entire top-level tree, including all ancestors and sibling branches regardless of status. The `blocked`, `closed`, and `in_progress` views work the same way across **all** issue types; trees without a matching member are hidden. Explicit focus still narrows the view, and collapse settings remain in effect. The `all` view includes every issue returned by `bd`, including normally hidden gates and templates. Filtering never changes the loaded source or depends on labels or derived readiness. Parents and descendants are arranged from explicit parent relationships (not issue-ID prefixes or blocking dependencies). Visible siblings — top-level roots and children at every depth — are ordered by priority ascending (`P0` first, missing priority last), then creation instant descending (newest first, missing date last); equal instants compare as the same moment regardless of timezone, and remaining ties fall back to issue ID ascending. Tree guides show nesting; missing parents leave an issue at the root. Each row has a status glyph and priority (`P?` means unavailable). The **title** is colored by type: epic purple, feature green, chore orange, bug red, task/unknown gray. The selected row is highlighted. The right **Details** panel shows type, raw status, priority and a rendered Markdown description; `No description provided.` means none was supplied. Resizing can rewrap the text and clamp its scroll position.

Parent rows show `▾` when expanded and `▸` when collapsed; leaves show no branch marker. Collapsing hides only descendants of matching branches, not the selected parent or any issues in `bd`. Press `z` again to expand; nested collapsed branches retain their own state. Collapse state is independent for the full tree, each focused root, and each marked-focus snapshot. Search runs in the current filtered/focused scope (including collapsed descendants). Searching a collapsed match or restoring a selected issue after refresh reveals only its ancestor path; unrelated branches stay collapsed. `@` can reveal a hidden real parent by switching to the `all` view with feedback; ordinary search/navigation never does so. A leaf does nothing and shows a short footer message.

### Dependency order

Press **`o`** in normal browsing to toggle between the default hierarchy and
**Dependency** order. Dependency order flattens every issue in the current
filter, focus or revealed-tree scope, including collapsed descendants. Explicit
`blocks` prerequisites come before their consumers, even across epics; parent
relationships do not imply blocking. Available issues use the same priority,
creation-date and ID tie-breakers as hierarchy siblings.

Rows show nearest-epic membership and direct prerequisite IDs. Prerequisites
outside the current scope or missing from the loaded data remain listed with
those labels; they do not pull extra issues into the scope. Cycles are marked
`cycle`, and downstream issues are marked `waiting on cycle`. These notices
describe the scoped graph, not a readiness guarantee. Full context wraps in
the scrollable Details panel when a row is clipped.

Search and navigation follow the flat order. Collapse is inactive in dependency
mode; switching back restores saved hierarchy collapse choices, selecting a
visible ancestor if necessary. Tree reveal in dependency mode does not erase
those choices. Each List/Focused workspace retains its own ordering mode across
Tab switches and refreshes. Ordering is session-local and never writes to `bd`.
Search, dialogs and chords still own their keys: `f o` filters open trees and
`c o` sets open status rather than toggling order.

### Marking and focusing multiple issues

Ephemeral issues (wisps) are intentionally excluded from the loaded issue list, including the `all` filter.

- **Space** marks the cursor issue and all descendants in the normalized parent tree, including collapsed or filter-hidden descendants. Navigate to another branch and press Space to add it. Marked items show `✓`; unmarked items show no marker. The cursor has a separate `▸` indicator. The heading counts all marked IDs, including hidden ones.
- Space on a fully marked branch clears that branch. Space on a partially marked branch marks every current member. Space on a leaf toggles only that leaf, so you can exclude it from a marked branch.
- **`w`** focuses the marked IDs together; press `w` again to exit without clearing marks. The active filter still applies. Unmarked ancestors are omitted and matching marked descendants are promoted; deliberately unmarked descendants stay excluded. With no marks, `w` focuses the cursor issue's current subtree instead.
- Marks are session-local ID snapshots. Refresh retains surviving IDs and prunes deleted ones; new or reparented-in descendants are not automatically marked. Press Space on a partially marked parent to include its current descendants.
- Marked focus takes its own snapshot when entered. Changing marks while focused affects the next focus entry, not the current scope. Refresh keeps surviving focused members; losing every member exits focus with feedback. Filter-hidden members remain in the snapshot. The no-mark subtree focus instead follows current descendants and exits if its root disappears.
- Marking and focusing do not write to `bd`. Edit, labels, status and delete still target only the cursor issue, not all marks. Space in a text field remains literal input.

### Cycling between List and Focused views

**Tab** switches between the saved **List** and **Focused** workspaces. The heading identifies the active workspace. Before the first `w`, Tab explains how to establish focus without changing the view.

Each workspace retains its filter, selected issue, Issues and Details scroll, confirmed search, collapsed branches and tree reveal. Returning to List restores its prior filter, including the startup `open trees` default. Tab resumes the retained focused snapshot even if marks have since changed; `w` from List deliberately creates a new focus from the current marks or cursor. As before, `w` exits active focus while keeping the current issue selected where the restored List filter admits it; use Tab to restore List's previous selection and scroll instead.

`P` and filter changes affect only the active workspace. A Focused workspace can temporarily show a revealed tree or an unfocused filter without changing the saved List. Marks and uppercase `W` live-refresh preference are shared across workspaces; switching views does not start another loader or watcher. Deleted IDs are pruned on refresh, and surviving selections are restored by ID. Losing the entire focused membership returns to List; a focus merely hidden by its filter remains resumable. These workspaces last only for the current session. Tab cannot switch views through a search prompt, dialog, editor or pending chord.

`p` selects the issue's real parent **without changing the filter or leaving focus**. It expands collapsed ancestors when needed. If the parent is filtered out, outside focus, missing, or nonexistent, the footer explains why selection stays put. Use `@` instead when you want to leave focus or switch to `all` to reach a hidden parent.

`P` reveals the **complete tree of the highest parent**, including every status and issue type, selects its root, and expands its branches. The heading shows `tree <root-id>`. Missing parents and cycles use the same normalized roots as the ordinary tree. Reveal clears focus and persists across manual/watch refreshes, recomputing membership after reparenting; deleting the revealed root exits with feedback. Choosing any `f` filter (even the current one) or toggling `w` clears reveal. Search, Details, status editing, and collapse work inside the revealed tree; unrelated collapsed branches are preserved. Press `P` again to return to the root. In the default `open trees` view, `p` navigates to an already-visible parent and `P` re-anchors and expands its tree.

### Keyboard modes and controls

In normal mode, `j`/`k` select the next/previous issue, `gg` selects the first,
and `G` selects the last. `d`/`u` scroll **Details** by half its visible height
without moving the issue selection or Issues viewport. Scrolling stops at the
last full viewport; selecting another issue resets Details to the top. Reloading
the same issue preserves its position where possible. Hidden Details retain
their position until the panel is visible again.

Run `bdv --help` for the complete, grouped key catalog; the same catalog supplies normal-mode and modal footers. **Normal** owns navigation, search initiation, issue actions and watch/filter controls. **Search** owns its query until Enter or Esc. **Metadata**, **Labels**, **Delete**, and the unfocused **Creation** form own their modal keys; a focused creation field owns text editing instead. The one-second **Status** and **Filter** chords own the next key and cancel on an unrelated key. The external **Editor** owns keyboard input until it exits. Ctrl+C quits in bdv-owned modes except while the palette is open; while an external editor runs its own keys take precedence. All other normal shortcuts are suppressed while another mode is active. Printable characters in search, label, delete and focused creation fields are literal input, even when they are normal-mode shortcuts. Mouse hover selects a visible Issues row and targets `z` if your terminal forwards mouse-motion events; leaving Issues rows (including borders, blank rows, footer or Details) clears the target. Keyboard navigation, refresh and resize also clear it.

Press `?` in **Normal** mode to open the grouped key palette. It lists the active shortcuts and the keys available after `c` (status), `f` (filter), `n` (creation field jumps), and other modal transitions, without running any of them. `j`/`k` or Up/Down scroll, `d`/`u` or Page Down/Page Up page, Home/End jump, and `Esc` or `?` closes it; mouse movement and other keys cannot reach the issue list while it is open. The palette reflows on small terminals and closing leaves selection, Details position, focus and search unchanged. In a text field `?` remains ordinary text. While the palette is open, even Ctrl+C is consumed rather than quitting.

Search matches _literal_ substrings of issue **IDs or titles**, including collapsed descendants within the current filtered and focused scope; it is not a regular expression, does not search descriptions, and never filters the hierarchy. Typing in `/` previews the next match at/after your original selection (wrapping to the first), revealing only its collapsed ancestors, highlighting matching text and showing a match count. A query with any uppercase letter is case-sensitive; an all-lowercase query matches without regard to case. `Enter` confirms the query and keeps the selected match visible; `Esc` cancels the prompt and restores the original selection, Issues scroll, Details scroll and preview-expanded branches without replacing the previous confirmed query. Backspace removes a character. A query with no matches returns to the original selection and displays `No matches`. `]`/`[` search the current scope only and reveal collapsed matches as selected; if no query was confirmed, they do nothing.

The status chord shows its choices and one-second countdown in the footer. Press `c` in normal mode, then a choice before the timeout; `Esc`, an unrecognized second key, or timeout cancels without writing. `Ctrl+C` quits even while the chord is pending. A status update runs asynchronously for the issue selected when the chord began; pressing `c` while its write is pending cannot submit another update. A successful update that no longer matches the active filter leaves the source list intact but moves selection to a visible issue. If `bd` refuses an update or refresh fails, the footer reports the error; a failed write may be ambiguous, so inspect the issue before trying again. A successful write followed by a failed reload should be retried with `r`, **not** another status update. Search, forms, label editing, metadata and the external editor do not interpret `c` as a status chord.

The filter chord shows its choices and one-second countdown in the footer. Press `f` then `o` for all open issues (including epics, features, bugs and chores), or `a`, `b`, `c`, or `i` for all issues, blocked, closed, or in-progress issues before the timeout. The startup `open trees` default has no chord key; restarting bdv restores it. `Esc`, an unrecognized second key, or timeout cancels without changing the filter; `Ctrl+C` quits. Filtering reconciles the selected issue, Details and scroll position by ID where possible, retaining focus and its watch preference. Normal-mode `f` does not enter focus.

Focus (`w`) intersects the marked snapshot or fallback cursor subtree with the active filter. Under the `open trees` default, eligibility still comes from each issue's full-tree root, so focus can be empty even with surviving members. Focus does not turn watching on or off. Watching starts **off**; uppercase `W` toggles it independently of focus and filter. While on, bdv reloads the complete project about once per second and rebuilds the current filtered, focused and collapsed view. The Issues heading shows `watch off`, `watch on`, `watch error`, or `watch paused`, alongside `FOCUS <issue ID>` for subtree focus or a focused-member count for marked focus. `watch on` remains visible during refreshes. A failed refresh keeps the last good list and Details available and retries while watch is on; `r` forces a reload in either state. Turning watch off stops automatic refresh without clearing the current view. Exiting focus does not turn watch off. `@` selects the cursor issue's real parent, revealing collapsed ancestors as needed; it exits focus if the parent lies outside the focused scope and switches to `all` with feedback only if the parent is excluded by the active filter. If there is no parent or it is missing, the footer explains why nothing changed.

### Issue creation form

Press `n` in normal mode to open the task creation form. The eight unique field hints are `I` ID, `T` title, `D` Markdown description, `P` priority, `S` status, `L` labels, `A` parent and `E` dependencies (prerequisites). From the unfocused form, type a hint to edit its field; letters typed while editing are text, not commands. Left/Right, Home/End, Backspace and Delete edit text. `Enter` or `Esc` leaves a focused field. In the description, `Ctrl+O` inserts a newline while `Enter` still leaves the field. From the unfocused form, `Esc` cancels; `Enter` validates, then creates the issue asynchronously. The form stays open during the write and cannot submit a second time. After a successful reload, the form closes and selects the new issue by the ID returned by `bd` when it belongs to the active view, expanding collapsed ancestors if needed. Otherwise the current filter, focus/reveal and selection remain intact, and the footer reports the saved ID as outside the current view. New issues are not automatically added to marks or a marked-focus snapshot.

Title is required; ID, priority and other fields are optional. A blank ID asks `bd` to generate one (with a parent, typically a dotted child ID); the returned ID is displayed after creation. Priority accepts `0`–`4`, status accepts `open`, `in_progress`, `blocked`, `deferred` or `closed`, and labels/dependencies are comma-separated. ID, parent and prerequisite IDs cannot contain whitespace, commas or colons. Blank priority leaves the bd default in place. `E` names **existing issues that block the new issue**: the new issue depends on them, not the reverse. Invalid entries are marked on the form before any write; correct the field and press `Enter` again from the unfocused form.

On a write failure the form keeps its values for inspection or copying; it never retries that write. A failed command may still have created an issue: inspect the project before opening a new form. If `bd` returns an ID but fails to set the requested parent, that issue already exists; repair its parent rather than submitting another copy. A successful write followed by a failed or incomplete list refresh keeps the form open; unfocused `Enter` retries **only the reload** of that known ID. `Esc` closes the form if you prefer to inspect or reload manually.

### Editing labels

Press `l` on a selected issue to open a continuous, prefilled comma-separated label input. Use Left/Right, Home/End, Backspace and Delete to edit; all letters (including normal-mode shortcuts) are text, and mouse hover cannot change selection. `Enter` saves the entire replacement label set asynchronously; `Esc` cancels without writing. Empty input clears all labels. Whitespace around each label is trimmed and duplicate labels are removed; extra commas or empty entries are rejected. While saving, the modal blocks further input and pauses watch if it was on. Once saved, bdv reloads by the issue's ID, preserving selection and focus (or leaving focus if the issue is outside its scope). Watch refreshes during typing update the underlying issue list without replacing your draft.

On a validation or update error the modal retains your draft and shows the error; correct it and press `Enter` again. A failed `bd` update can be ambiguous: inspect the issue before retrying. If the write succeeded but the list reload failed or omitted the issue, `Enter` retries **only the reload**, not the label write; `Esc` closes the modal to inspect manually. Updated labels appear in Details and the metadata flyover.

### Deleting an issue

Press uppercase `D` to open a modal showing the selected issue's exact ID and title, and a fresh preview of IDs whose links will be removed. Only the selected issue is deleted; related issues are **not** cascaded. Incoming children/dependents are orphaned (lose a parent or prerequisite); outgoing parents/prerequisites merely lose the deleted issue's link. Use Up/Down or Page Up/Page Down to scroll long impact previews. Type the displayed issue ID **exactly**, then press `Enter`. When any relationships are affected, a second prompt requires `ORPHAN` for incoming children/dependents, or `LINKS` when only outgoing links are lost, followed by `Enter`. A final fresh impact check occurs before the asynchronous delete; changed links reset both confirmations and require review. `Esc` cancels without writing (`n` also cancels with empty input, unless the selected ID begins with `n`, in which case it types the ID). Other normal-mode keys and mouse hover cannot act through the modal; repeated submissions during deletion are ignored.

On success bdv refreshes the issue list and selects the next surviving visible issue (or previous if none). Deleted IDs are pruned from marks and marked focus; surviving focused members remain. Focus exits if its fallback subtree root or all marked-focus members disappear. Confirmed search remains available and stale watch/metadata results cannot replace the refreshed selection. If the delete command fails, inspect the project before another attempt: a write failure may be ambiguous. If deletion succeeded but refresh failed, `Enter` retries **only the reload**, never another delete; `Esc` closes the modal for manual inspection.

### Metadata flyover

Press `m` on a selected issue to see its parent, blocking prerequisites (`Depends on`), issues it blocks (`Blocks`), labels, creation/start/update timestamps and creator. Metadata is sourced from the issue list and an additional asynchronous `bd show` request; if `show` fails, available list metadata remains visible with a `Show unavailable` message. Absent fields display **Not available**, whereas known-empty relationships or labels display **None**. In particular, `Started` is shown only when `bd` supplies `started_at`; it is never inferred from status or update time. Available timestamps retain their RFC3339 offset and precision.

The flyover is **modal**: `j`/`k` or Up/Down scroll by a line; `d`/`u` or Page Down/Page Up scroll by half a viewport. `m` or `Esc` closes it and restores the underlying selection, Details position and search/focus context. Other background keys, including `q`, and mouse hover do nothing while it is open; `Ctrl+C` still quits. If an existing search prompt is open, typing `m` adds `m` to that query rather than opening metadata.

## Editing and recovery

Press `e` in normal mode to edit a selected issue. `bdv` uses `$EDITOR` when nonblank, then `$VISUAL`, then `vi`. Set a command with optional arguments; POSIX-style single/double quoting and backslash escapes allow paths/arguments with spaces:

```sh
export EDITOR='"/path/to/My Editor" --wait'
# or
export EDITOR='nvim -u NONE'
```

This setting is parsed into arguments **without invoking a shell**: shell substitutions, pipes and environment expansion are not run. The temporary file path is passed as an additional, final argument; do not put a filename placeholder in `$EDITOR`. Use a terminal editor, or configure your graphical editor to wait for the file to close (such as its `--wait` option). If the editor is missing or its arguments cannot be parsed, the footer reports an error and no editor is launched.

The editor receives a private UTF-8 temporary file in this exact format:

```text
Title: New single-line title

Description:
Markdown description starts here.
```

Keep `Title: ` on line one, a **blank line**, and `Description:` alone on line three. The title cannot be empty or contain a newline. Everything after `Description:` and its newline is the description verbatim, including indentation and trailing newlines. The description may be empty; extra `Title:` or `Description:` text in the description is ordinary body text. Only title and description are editable this way; status, parent, labels and other metadata are not changed.

The terminal is handed to the editor and reclaimed when it exits; watch pauses during the handoff and persistence if enabled, then resumes without changing its on/off setting. In a Vim-like editor, `:wq` saves and exits, `:q` exits if unchanged, and `:q!` exits without saving **unsaved changes**. `:q!` does _not_ undo an earlier `:w`: bdv applies whatever is on disk when the editor exits successfully. An unchanged document causes no `bd` update; a changed document is validated and its changed fields are sent to `bd update` before bdv reloads the list. A successful/unchanged edit removes the temporary file.

If the editor exits with a nonzero code, the document is malformed, or `bd update` fails, **the file is kept** and the footer prints its path (`bdv-issue-*.md`). Copy that path immediately. Fix the underlying issue (for example, restore `bd` on `PATH` or resolve a project write error), inspect the retained file and preserve its title/description; correct missing headers if needed. `bdv` does **not** automatically retry that file: press `e` to open a fresh document for the same issue, paste the recovered changes into the valid format and save again, or apply them with `bd update` yourself. Do not discard the retained file until the issue reflects your edits. If a write succeeded but removing the temporary file failed, the footer reports that cleanup error; check the issue before applying the file again. An editor's own unsaved changes are not recoverable by bdv.

## Troubleshooting

- **Published changes do not appear / old controls still run:** check `type -a bdv` and `command -v bdv`. In this user's setup, the old native binary at `~/go/bin/bdv` precedes the current launcher at `~/.local/bin/bdv` on `PATH`. That direct binary bypasses release checks. Run `~/.local/bin/bdv /path/to/project` to use the launcher explicitly, or put `~/.local/bin` before `~/go/bin` in your shell's `PATH` and clear its command cache (`rehash` in zsh, `hash -r` in bash). Publishing updates the launcher's release source, not an older direct binary elsewhere on `PATH`.
- **`bd` executable not found / project not found:** install `bd` and check `bd --version`; run `bd where` from the intended directory, initialize one with `bd init` if needed, then press `r` in bdv. A standalone `bdv` binary does **not** include `bd`.
- **Blank project or unexpectedly missing rows:** verify the chosen directory (`bdv /path/to/project`) and `bd list --all` there; press `r` outside focus, use `f` then `a` to show all statuses, or exit focus with `w` to inspect the whole tree. Search highlights results but does not hide rows.
- **Icons look wrong / text is clipped:** choose a Nerd Font in the terminal, verify UTF-8 and color support, and enlarge the terminal. This repository cannot validate the appearance of your physical font.
- **No mouse selection:** mouse motion must reach the terminal application. Use `j`/`k` instead; modal and search modes intentionally ignore hover.
- **Editor does not return / edit failed:** configure `$EDITOR` with the correct executable/arguments and a wait option for graphical editors. Leave the editor normally, read the footer for a retained document path and follow the recovery instructions above.
- **A watch error appears:** the last successful issue list and Details remain available in any filter or focus; check `bd where`/`bd list` in the selected project, press `r` to retry immediately, or let enabled watch retry. With watch off, only manual reload runs.

For the precise installed `bd` JSON contract, see [the adapter notes](docs/bd-contract.md).
