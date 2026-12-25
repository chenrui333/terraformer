# Rehearse a two-account handoff

From this directory, replay the synthetic captures with a compiled Terraformer on `PATH`:

```sh
python3 -B run.py "$(command -v terraformer)"
```

The network-isolated CLI workflow runs the same example. It generates two version 2 inventories, a directed mapping, independent Terraform and OpenTofu states, and any declarations in a temporary private directory. Each capture advances the observation dates and state serials, not the workspace lineages. `migration-review --show-identities` supplies the private inputs for `migration-diff`. Both commands also run without identity disclosure. The script checks both outputs and removes the files on exit.

Read `expected.json` in order. Each `diff` compares that row to the preceding one. Names such as `destination.private` refer to the private subnet on the destination side, not node numbers.

- The destination starts with a VPC and two subnets. Provisioning adds a group without a state owner. The subnet moves from network to application state before the group does. Only the next review aligns.
- Compare **stable** with **still-dual**: both diffs exit 0, but only stable has a clean review. Dual running remains a manual decision. The failed handoff adds a duplicate claim, conflicting declarations and a long-expired deferral. Neither exclusion nor retention hides the duplicate.
- A denied subnet read makes a declaration unmatched even though the state and group still reference the subnet. The source declaration names the wrong partition. Rollback restores independent owners and complete observations. Its review aligns, but the diff exits 3 because coverage changed.
- Cutover models the source group draining to zero, not verified traffic movement. Retain the source network for the other subnet. Retirement drops the group from the complete source capture and transfers the private subnet back to network state. A missing observation is not proof of deletion; verify consumers and rollback needs separately.

The example performs no cloud reads, state changes or traffic switches.
