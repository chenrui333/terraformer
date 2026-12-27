# Explore a migration review offline

For an [assessment](assurance.md#read-it-in-a-browser), use `terraformer assess --format html` instead. It needs no Python, compares with the previous review and shows a candidate order.

Use this optional tool from a checkout with Python 3.9+ and a modern browser. It is separate from the Terraformer binary. Start with a completed [migration review](migration-review.md), not inventory, mapping or state JSON. For example, from the repository root:

```sh
umask 077
terraformer migration-review --source east.json --destination west.json \
  --mapping pairs.json --format json > review.json &&
python3 tools/migration-html/render.py review.json review.html
```

Open `review.html` directly in the browser with JavaScript enabled. No server, package install, cloud access or companion file is needed. Choose a new output path each time. The renderer refuses to overwrite files. Discard partial output after a failure. The example omits state, so expect incomplete ownership evidence. Supply verified state and bindings as described in the review guide. If using `--detailed-exitcode`, distinguish completed reviews with findings from command failures before rendering.

## Compare successive reviews

For a bilateral review, optionally include a [migration diff](migration-review.md).
Generate the diff from two private identity-bearing reviews of the same scope:

```sh
umask 077
terraformer migration-diff --before previous.json --after current.json > progress.json &&
python3 tools/migration-html/render.py current.json review.html --progress progress.json
```

Expand **Progress** for version 1 event counts by side and kind. The diff exit
code is separate from the current review outcome: 0 means unchanged, 2 means
changes and 3 means incomplete evidence. Events are not unique resources.
Recurring blockers can appear even with diff exit 0. Check the current review
outcome separately. Verify the input files belong together: the viewer
cannot authenticate the diff and never joins its events to nodes by ordinal.

## Read the evidence

- The headline uses the report's detailed exit code, not the renderer's process status. Expand collection coverage for both sides and counts of comparison findings. Complete collection does not imply complete configuration comparison.
- Search for a type, `#` and a node number, or a reason such as `duplicate ownership`. Filter by side, severity or review stage. **Blocked** follows the report's node flag. **Review** highlights other unresolved stages, cycles, shared nodes or unrecognized reasons. **Observed** covers the remaining nodes, not authorization to act.
- Use `#12` for an exact node number, narrow by resource type or jump to a page of 50 results. **Clear filters** returns to the full list. Appearance follows the system unless you select Light or Dark.
- When decisions are supplied, filter by classification or search for a status. Expand **Decisions** for counts and entries without a node. Decisions are annotations, not exemptions: even active retention leaves the node, dependencies and findings intact.
- Select a node for state numbers, collection position, guidance and direct links. Prerequisites are what this node needs; consumers depend on it. Verify inferred links and cross-account boundaries. Back retraces selections; Escape closes the details without clearing filters. Stage zero is unresolved. Positive stages are review batches, never execution order.
- Version 1 reviews source ownership only. In bilateral version 2, node and state numbers are local to each side. Follow a mapped counterpart to inspect its own evidence. A mapping does not prove common ownership. Check conflicting claims against both sets of bindings and lineages.
- An `other_side_owner` points to a claim in the opposite set of state files, not necessarily to a mapped counterpart. Opposite-side state numbers carry their side name. Verify bindings before resolving any claim.
- Scan completion is shown in UTC to the second when the report includes an observation. Missing or zero times show as unavailable. Check freshness independently; a reported time is not proof of origin.

## Privacy and limits

The page contains recognized vocabulary, ordinal references, scan completion times, counts, flags and topology. The renderer reads allowed AWS types from the checkout's [generated inventory table](inventory-capabilities.md), not from a list supplied by the report. It rejects duplicate JSON keys, drops identities even from `--show-identities` reports, omits configuration fields and values, and substitutes `unrecognized` for unfamiliar labels. Keep both files private: relationships and ownership patterns can be sensitive. The viewer does not validate provenance, perform full schema validation, display the impact list or replace the original report. No result proves disuse or authorizes a cutover, deletion or state change.

Run isolated fixture tests with `python3 -B -m unittest discover -s tools/migration-html`.
