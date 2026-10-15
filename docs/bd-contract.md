# Installed bd contract

`bdv` can use the supported JSON CLI in **bd 1.3.0 (Homebrew)**. List and
show have different relationship schemas; do not decode them as one wire type.

## Scope and decisions

- Task: `bdv-yse.1.1`; inspected the live project at
  `/Users/william/projects/bdv` using `bd -C … --readonly` only.
- User confirmed a **standalone executable** satisfies the launch requirement.
  No host-specific plugin integration is required.
- User permits organizational labels `bdv` and `mvp`. Their presence must not
  become an implicit filter that hides other project issues.
- Including closed issues is required by task `bdv-yse.1.3`.
- Search is implemented as literal smart-case matching on ID and title within
  the active issue scope: any uppercase letter makes the query case-sensitive.
  `/` opens an incremental preview without filtering the hierarchy; Enter
  confirms it, Esc restores the prior selection without changing the last
  confirmed query, and `n`/`N` navigate matches with wrap feedback.
- In normal mode `f` focuses the selected issue and every descendant in its
  explicit parent tree; pressing `f` again restores the full tree while
  retaining the current selection and viewport when possible. The Issues
  heading shows `FOCUS <root ID> · watch on` while focused, keeping `watch on`
  during an asynchronous refresh, `watch error` after a failed refresh, or
  `watch paused` while an external editor owns the terminal. Focus polls the
  full supported `bd` issue list once per second; only one load can be in
  flight. Changes to status, description, creation, deletion and parentage
  reconcile selection/details by ID. Removing the focused root returns to the
  full tree. Failed polls keep the last good issue set and show an error while
  subsequent polls retry. Exiting focus stops polling; editor handoff pauses
  and resumes with a new generation so older responses cannot overwrite it.
  `/`, `n`, and `N` operate on the visible focused rows; typing `f` in the
  search prompt enters search text rather than changing scope. Within focus,
  `@` follows visible parents; at the focused root it exits focus and selects
  its parent if that parent exists. A root with no parent, or a missing parent,
  stays focused with explanatory feedback. `f` exits regardless.
- In normal mode `e` opens the selected issue's title and description in an
  external editor, with the terminal handed off until it exits. `$EDITOR`
  takes precedence, then `$VISUAL`, then `vi`; arguments and quoted paths are
  split without executing a shell. The private temporary document ends in a
  separate path argument. Only the final saved file is applied using supported
  `bd update` commands: exiting without a write changes nothing, `:wq` saves,
  and `:q!` discards unwritten changes but retains an earlier `:w`. After
  returning, the issue list reloads while preserving focus, selection, and
  Details scroll where possible. A missing/invalid editor is shown in the
  footer; nonzero editor exit, malformed document, or failed `bd update` shows
  a retained temporary file path for manual recovery. The watch stays paused
  through the update and restarts only after processing the edited file.
- Other epic defaults remain **provisional**, not confirmed requirements:
  `d`/`u` scroll half a viewport; initial editable fields title/description.
- Started time must come from `started_at`, never status, `updated_at`, edge
  creation time, or issue ID. Absence means **Not available**.
- Initial inspection performed no live mutations, tests, commits, pushes, or
  dependency installation. The isolated follow-up validation below also checks
  update round trips.

## Commands and process boundary

Use argument arrays, not shell interpolation. Bind every invocation to the
selected project with `-C`; an empty JJ workspace is not itself a bd project.
Read stdout as JSON and retain stderr separately. Check exit status before
accepting a result. The observed list command emitted a `beads.role` warning on
stderr while returning valid JSON and succeeding; do not modify user config to
suppress it.

| Operation                  | Command after `bd -C <project>`                                   | Contract                                                                                                                            |
| -------------------------- | ----------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------- |
| Locate project             | `--readonly where --json`                                         | Object with active store location; honors redirects according to help.                                                              |
| Read issue set             | `--readonly list --all --limit 0 --json`                          | Array; no normal result cap; includes closed.                                                                                       |
| Include hidden classes too | Add `--include-gates --include-infra --include-templates` to list | `--all` removes the closed filter, not these separate default exclusions. Decide explicitly whether the app includes these classes. |
| Read detail                | `--readonly show --json --id=<id>`                                | Array even for one ID; repeat `--id` for multiple IDs.                                                                              |
| Read reverse relations     | Add `--include-dependents` to show                                | Adds related-issue stubs; do not assume full metadata despite help wording.                                                         |
| Read outgoing relations    | `--readonly dep list <id> --direction down --json`                | Related issues with `dependency_type`; down is the default.                                                                         |
| Read incoming relations    | `--readonly dep list <id> --direction up --json`                  | Related issues that depend on the requested issue.                                                                                  |
| Update title               | `update <id> --title <title> --json`                              | Supported by help; use an explicit single ID.                                                                                       |
| Update description         | `update <id> --body-file - --json`                                | Description supplied on stdin; `--stdin` is an alias.                                                                               |
| Update status              | `--sandbox update --json --status <status> -- <id>`               | Only `open`, `in_progress`, `blocked`, `closed` are user-selectable; read back with `show` before confirming.                        |

Example observed `where --json` output (complete):

```json
{
  "database_path": "/Users/william/projects/bdv/.beads/embeddeddolt",
  "path": "/Users/william/projects/bdv/.beads",
  "prefix": "bdv",
  "schema_version": 1
}
```

Use this for context discovery, not permission to read/write Dolt internals.
JSONL is a passive export, not the authoritative adapter interface.

## Limits, inclusion, and filtering

- List defaults to **50 results**. Always pass `--limit 0` for complete loading;
  do not detect completeness from the current small backlog.
- `--all` includes closed issues; default list excludes closed. During initial
  inspection, `list --all --limit 0 --status closed --json` returned `[]`.
  The isolated follow-up validation demonstrates closed inclusion with a row.
- `--offset` works **only under proxied-server**. On this embedded project,
  `list --all --limit 0 --offset 1 --json` failed with exit 1 and
  `Error: --offset is only supported under --proxied-server`.
  Do not implement offset paging on this backend.
- `--max-rows`/`BEADS_MAX_ROWS` can impose a separate circuit breaker. Help
  specifies exit 2 if exceeded; `--max-rows 0` disables it for an invocation.
  A nonzero exit is not an empty successful list.
- Avoid `--brief` when full text is required and `--skip-labels` when labels
  are required: they deliberately omit data. List JSON is flat structured data
  even though human output defaults to a tree.
- `--parent <id>` selects children; build recursive descendants from the full
  parent graph, not an assumed recursive query.
- Stored statuses advertised by list help: `open`, `in_progress`, `blocked`,
  `deferred`, `closed`. The isolated real-bd transition check read back
  `open`, `in_progress`, `blocked`, and `closed`; preserve raw strings on reads
  (including unknown values). An unresolved prerequisite appears in `bd
  blocked --json` even while `show --json` reports the stored status `open`;
  conversely, a manual `--status blocked` persists with no prerequisite and
  remains `blocked` after its prerequisite closes. Never derive or overwrite
  stored status from prerequisite readiness.
- Multi-status filtering uses one comma-separated `--status` value. Repeating
  that flag silently replaces the previous value.
- CLI title/description substring filters are case-insensitive. They do not
  establish the provisional application's smart-case search semantics.

## Issue fields and relationships

Observed common fields: string `id`, `title`, `description`, `status`,
`issue_type`, `owner`, `created_by`; integer `priority`; timestamp strings;
string-array `labels`. Free text also includes `acceptance_criteria` and
`notes` where populated. `owner` is not evidence of an assignee or creator.
Optional fields such as `parent`, `started_at`, and empty relationships can be
omitted. Root issues have no `parent`; do not derive parents from dotted IDs.

The issue browser constructs its flat preorder tree from explicit `parent`
fields, not `blocks` edges or dotted ID prefixes. Roots and siblings sort by
ID, so a list refresh cannot reshuffle the tree. Unknown parents become roots;
when malformed data contains a parent cycle, the smallest-ID member becomes a
root and the other relations remain visible. Rows carry depth, last-sibling,
and ancestor-continuation flags for rendering indentation and branch guides.

The Details panel shows the selected issue's ID/title and textual type, status,
and priority above the complete `description`. It renders Markdown through
Glamour at the available panel width, reflows on resize, and shows a clear
empty-description message. Issue text cannot inject terminal controls; very
narrow panels fall back to wrapped plain Markdown. The wrapped lines remain
available for independent Details scrolling. In normal mode d/u move by half
the visible Details height without changing issue selection; the Details title
shows visible line range and total when content overflows. Scrolling stops at
the last full viewport, clamps after resize or refresh, resets on a new issue,
and preserves position for the same issue on reload. Compact widths hide
Details without discarding its scroll position, which is clamped when widened.

### List: edge records

This is a field-selected excerpt of a genuine row from
`list --all --limit 0 --json`; omitted fields are not represented as absent
in the original row:

```json
{
  "id": "bdv-yse.1.3",
  "title": "Implement structured bd issue reads and updates",
  "status": "open",
  "priority": 1,
  "issue_type": "task",
  "created_at": "2026-10-03T01:50:22Z",
  "updated_at": "2026-10-03T01:50:22Z",
  "labels": ["bdv", "mvp"],
  "dependencies": [
    {
      "issue_id": "bdv-yse.1.3",
      "depends_on_id": "bdv-yse.1.1",
      "type": "blocks",
      "created_at": "2026-10-03T01:50:22Z",
      "created_by": "William Ye",
      "metadata": "{}"
    },
    {
      "issue_id": "bdv-yse.1.3",
      "depends_on_id": "bdv-yse.1",
      "type": "parent-child",
      "created_at": "2026-10-03T01:50:22Z",
      "created_by": "William Ye",
      "metadata": "{}"
    }
  ],
  "dependency_count": 1,
  "dependent_count": 4,
  "comment_count": 0,
  "parent": "bdv-yse.1"
}
```

- A `blocks` edge is **blocked issue → prerequisite**:
  `.1.3` depends on `.1.1`; `.1.1` blocks `.1.3`, not the reverse.
- A `parent-child` edge is **child → parent**. Keep it out of the UI's
  prerequisite/blocks lists and use it for hierarchy.
- Edge `metadata` is a JSON-encoded **string**, not an object in this output.
- Reverse the `blocks` edges from the full issue set to obtain dependents.
  Preserve unknown relation types rather than treating every edge as blocking.
- Do not use counts as relation lists: this row's list `dependency_count` is 1,
  while show reports 2 because it includes the parent in its dependency array.

### Show: related-issue records

`show --json --include-dependents --id=bdv-yse.1.1` returned an array with one
issue. Its outgoing dependency has `id: "bdv-yse.1"` and
`dependency_type: "parent-child"`, plus the parent's populated fields.
Its incoming records include this complete observed stub:

```json
{
  "id": "bdv-yse.1.3",
  "title": "Implement structured bd issue reads and updates",
  "status": "open",
  "priority": 1,
  "issue_type": "task",
  "created_at": "0001-01-01T00:00:00Z",
  "updated_at": "0001-01-01T00:00:00Z",
  "dependency_type": "blocks"
}
```

Unlike list edges, show relations use `id` and `dependency_type`, not
`issue_id`/`depends_on_id`/`type`. Dependencies are prerequisites or parents;
dependents are incoming references. `--brief-deps` also produces zero-timestamp
stubs for outgoing dependencies. Join against complete list rows or fetch
details before showing related-issue audit metadata. Observed `dep list …
--direction up --json` returned populated related issues, not edge records,
despite help describing them as “dependency records.”

Show also returned a string `revision` (for this task,
`"-3843578893762861993"`). Treat it as opaque, not an integer timestamp or a
supported title/body concurrency guard.

### Metadata flyover presentation

`internal/app/metadata.go` exposes `metadataLines(selected, all, shown)` as a
pure line builder. `all` is the complete issue set (not the visible focused
subtree); `shown` is an optional matching `bd Show` issue. The selected list
row supplies metadata when Show omits a field; a populated Show field wins.
Related IDs resolve title/status from the complete list, then Show's related
stub if a full row is unavailable or incomplete. Missing references still
display their IDs, and missing title/status display `Not available`.

`Parent` uses the explicit `parent` field, falling back only to an outgoing
`parent-child` edge; it never uses a `blocks` edge or an ID prefix. `Depends
on` uses outgoing `blocks` edges (`issue_id` is selected), while `Blocks` uses
incoming `blocks` edges (`depends_on_id` is selected), including reverse edges
from the complete list and Show dependents. Unknown edge types are ignored for
these headings. Empty relations show `None`. Missing labels show `Not
available`, an explicitly empty labels array shows `None`; missing creator
and timestamps show `Not available`. Created, Started, and Updated come only
from the respective issue fields and retain their RFC3339 timezone and
fractional seconds. In particular, absent `started_at` is never inferred
from `updated_at` or the issue status.

Press `m` on a selected issue to open a modal flyover. Its heading shows the
visible line range when metadata exceeds its viewport; `j/k` or arrow keys
move one line and `d/u` or Page Down/Up move half a viewport. `m` or Esc closes
it. Background keys (including `q`, `r`, `f`, `e`, `/`, and `@`) and mouse
selection do nothing while open; Ctrl+C still exits the program. Closing
preserves the selected issue, Details position, and focus/search context.
Resize reflows and clamps the metadata viewport. The flyover starts from
the complete loaded list and fetches richer Show data asynchronously when
available; Show failures appear in the flyover without removing list-derived
metadata. Results for a closed or different issue cannot replace the current
flyover.

## Timestamps and missing values

This task's actual list and top-level show audit fields were:

```json
{
  "id": "bdv-yse.1.1",
  "created_at": "2026-10-03T01:50:20Z",
  "created_by": "William Ye",
  "updated_at": "2026-10-03T01:56:14Z",
  "started_at": "2026-10-03T01:56:14Z"
}
```

- These are RFC3339 timestamp strings with UTC `Z`. Preserve timezone when
  displaying; parse RFC3339-compatible fractional precision rather than relying
  on this sample's whole-second precision.
- `started_at` exists in this installed version and was omitted on open rows.
  Its equality to `updated_at` here does not establish equivalence in general.
- Missing/null/empty timestamps and Go zero time
  `0001-01-01T00:00:00Z` mean unavailable for display, not a real event date.
- Edge `created_at` dates the relation, not the issue or its start.
- Initial inspection observed no closed-row timestamp shape. The follow-up
  project confirms an optional RFC3339 `closed_at`; do not make it mandatory.

## Creation: confirmed bd 1.3.0 contract

`bd -C <project> --sandbox create --json --type task --title <title>
--body-file -` accepts Markdown on stdin and returns a single JSON issue object
with its actual `id` (not an array). Optional `--priority 0..4`, `--status`,
`--labels <comma-separated>`, and `--parent=<id>` persisted in an isolated
project. bd rejects `--id` combined with `--parent`: for both fields, create
with the explicit ID first, then use `bd update --parent=<id> -- <new-id>`.
This is not atomic; if reparenting fails, keep and report the created ID so
the user can repair its parent without creating a second issue. Omitting ID
allows `--parent` to generate a dotted child ID in the single create call.
Empty stdin requires `--allow-empty-description`. Repeated
`--deps=blocked-by:<prerequisite-id>` makes the **new** issue depend on those
existing issues (its `blocks` outgoing edges); `--deps=blocks:<id>` reverses
the relation and must not be used for prerequisites. Parentage is its own
`parent-child` edge. Missing prerequisite and duplicate explicit ID return
nonzero errors. `Client.Create` never retries and does not read after create:
a failed command or unreadable successful response may represent a persisted
issue, so inspect the selected project before attempting another create.

The real-bd adapter round-trip test is opt-in: set
`BDV_TEST_ISOLATED_BEADS_PROJECT` to an initialized disposable project beneath
the system temporary directory. It does not initialize or modify the live
repository's Beads store.

## Updates: supported flags

- Send title and description together for one ID if both changed:
  `bd -C <project> update <id> --title <title> --body-file - --json`, with the
  description on stdin. Do not carry `--readonly` into an intentional write.
- Clearing description through file/stdin requires
  `--allow-empty-description`; otherwise an empty replacement is guarded.
  `--description <text>` is also supported.
- Help supports `--status`, `--parent <id>` (empty removes parent),
  `--add-label`, `--remove-label`, and `--set-labels` (replaces all labels).
  `Client.SetLabels(ctx, id, input)` takes comma-separated labels: trim each
  component, keep the first of duplicates, and reject empty components
  (including leading/trailing commas). A literal comma inside an individual
  label cannot be represented by this simple input format. Blank/whitespace-only
  input clears the set. It reads a fresh `show` first and skips the write when
  the sets match regardless of order.
  Otherwise use `bd -C <project> --sandbox update --json --set-labels
  <joined-labels> -- <id>`; an empty flag value clears all labels. No other
  fields are supplied. Invalid input is rejected before bd; read failures
  prevent writes. CLI write failures include stderr and require inspecting
  the issue before retrying. Re-read after success; there is no revision guard
  on concurrent label updates.
- `Client.SetStatus(ctx, id, status)` accepts precisely `open`,
  `in_progress`, `blocked`, `closed` with an explicit nonblank ID. It invokes
  only `bd -C <project> --sandbox update --json --status <status> -- <id>`,
  then reads `show --json` and returns that issue only if the stored status
  matches the request. Do not accept command output text as proof of success.
  Invalid requests do no IO. A bd write failure retains stderr and exit status
  and instructs inspection before retrying; a failed or mismatched read-back
  likewise reports ambiguity instead of claiming success. This is not an
  optimistic concurrency guard: another actor can change status between calls.
  With a live prerequisite, `bd update --status closed` exited 1 and printed
  `cannot close blocked issue: <id> is blocked by [<prerequisite>]`; do not
  force closure or silently alter the requested status. Closing the prerequisite
  left a manually stored `blocked` unchanged, and `--status open` reopened a
  formerly closed issue.
- Always specify one intended ID. In noninteractive sessions, missing IDs are
  errors unless the user enabled `BD_LAST_TOUCHED_FALLBACK`; never rely on that
  fallback. `show` can participate in last-touched selection in normal use.
- Multi-ID updates are not atomic across IDs; partial failure exits nonzero.
  `--if-status` and `--if-assignee` provide guards for those fields, not an
  observed optimistic title/body revision guard. Help documents exit 13 when
  every failure is a stale guard, and exit 1 for general failures.
- Initial inspection did not exercise writes. Follow-up validation confirms
  exact title/body whitespace preservation and empty-description clearing.
  Single-issue transaction behavior remains unverified. Re-read with show
  after successful persistence; retain recovery content on failure.
- `list --watch` implies a human pretty display; show also has `--watch`.
  Neither help establishes a machine JSON event stream or a two-second SLA.
  Async polling of ordinary JSON reads is the conservative adapter option.

## Deletion: confirmed bd 1.3.0 contract

In a disposable Beads project, `bd delete <id> --dry-run` previewed one
standalone issue with no changes and showed a child's outgoing parent link.
For a parent or prerequisite with dependents it exited nonzero and requested
`--cascade` or `--force`; `--readonly` rejected even `--dry-run`. Without
`--force`, `bd delete <id>` likewise refused linked parent/prerequisite
deletion. `bd delete <id> --force` removed **only** the specified parent or
prerequisite and its links; child/dependent records survived with their
parent/prerequisite relation removed.
Never pass `--cascade`, extra IDs, or rely on parsing dry-run text for impact.
The CLI also updates text references in directly connected issues.

`Client.PreviewDelete(ctx, id)` uses fresh readonly
`show --json --include-dependents --id=<id>` and returns sorted unique direct
IDs losing a relationship, from **both** the target's dependencies and its
dependents. Only incoming child/dependent IDs lose a parent/prerequisite
when deleting the target; outgoing IDs (the target's parent/prerequisites)
lose a link to the target but are not themselves orphaned. A UI can distinguish
the two using the target's `Show(...).Dependents` and `.Dependencies`; label
the combined preview as *relation loss*, not a list of orphaned issues.

`Client.Delete(ctx, id, approvedImpact)` rereads that impact, requires an exact
set match (nil/empty permits standalone deletion only), then rereads once
more immediately before issuing
`bd -C <project> --sandbox delete --force -- <id>`. A changed set or changed
relation type between its reads aborts without a write; a changed preview
must be reconfirmed. Reads or CLI refusals surface the target ID; mismatches
and write failures also name impacted IDs. A write failure can be ambiguous:
inspect the project before retrying. The final re-check and `bd delete` are
**not atomic**; concurrent writers can change relationships between them.

## Editable issue document

The external editor receives a private temporary UTF-8 text file with this
structure (the blank line and both header lines are required):

```text
Title: Example issue title

Description:
Markdown text starts here.
```

`Title: ` begins the first line; the title must be nonblank and one line.
After exactly one blank line, `Description:` must occupy its own line.
Everything after that header's newline is the description, verbatim:
Markdown, leading whitespace, Unicode, empty descriptions, and trailing
newlines are significant. Additional `Title:` or `Description:` lines inside
the body are ordinary description text. Editors can add a final newline to a
description that lacked one; that newline becomes part of the new description.
Keep the first three lines intact; malformed headers do not update either
field and report how to repair the file.

The file is created with private permissions, and is removed after a valid
unchanged edit or successful update. Only fields whose text changed relative
to the original issue snapshot are sent to `bd update`; an unchanged file does
not call `bd`. On a parsing or `bd update` failure (including cancellation),
the error names the retained temporary file so its edits can be recovered
and retried. A successful write should be followed by `show` to refresh the
issue; the original snapshot is not a concurrency guard.

## Remaining evidence gaps

Uncommon relation types, custom statuses, redirects, proxied-server paging, and
write-response semantics were not observed. These are coverage limits, not
blockers for the installed read contract. Resolve UI defaults separately.

## Follow-up validation

An isolated temporary project with 55 issues returned all 55 through
`list --all --limit 0 --max-rows 0 --include-gates --include-infra
--include-templates --json`, including one closed issue. Its `closed_at` was an
RFC3339 UTC timestamp. This confirms closed inclusion and loading beyond the
default 50-row limit on the installed embedded backend. No live backlog data
was changed for this validation.

The adapter also passed title/description write round trips with Unicode,
quotes, shell-like literals, leading spaces, and trailing newlines. An explicit
empty description clears it. Show output preserves the direction of incoming
and outgoing `blocks` and `parent-child` relations. Loading from a nested
directory finds the same project. Writes were confined to temporary fixtures.
