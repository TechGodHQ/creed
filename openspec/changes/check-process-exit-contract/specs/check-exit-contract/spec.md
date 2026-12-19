# Check process-exit contract specification

## Requirements

### Requirement: Check exits zero when synchronized output matches
The real CLI SHALL exit `0` from `creed check` when every enabled target's
rendered output matches disk.

#### Scenario: Synchronized enabled output
- Given a synthetic project with one enabled `claude` target
- And `creed sync` has emitted the expected output
- When `creed check --target claude` runs
- Then the process exits `0`
- And no stdout or stderr diagnostic is printed

### Requirement: Check exits one on drift with a useful diff
`creed check` SHALL exit `1` when a rendered output differs or is missing, and
SHALL print the stable unified diff for the difference.

#### Scenario: Modified output
- Given synchronized output that is then modified on disk
- When `creed check --target claude` runs
- Then the process exits `1`
- And stdout contains a `--- a/`, `+++ b/` unified diff showing the rendered content

#### Scenario: Removed expected output
- Given synchronized output that is then removed from disk
- When `creed check --target claude` runs
- Then the process exits `1`
- And stdout contains a `--- /dev/null` creation diff for the expected path

### Requirement: Check exits two on fatal setup errors
`creed check` SHALL exit `2` when the project manifest is missing or cannot be
parsed, with the diagnostic on stderr and nothing on stdout.

#### Scenario: Missing manifest
- Given a directory with no `.creed/manifest.yaml`
- When `creed check` runs
- Then the process exits `2`
- And stderr contains a `creed:` manifest diagnostic

#### Scenario: Malformed manifest
- Given a `.creed/manifest.yaml` that is not valid YAML
- When `creed check` runs
- Then the process exits `2`
- And stderr contains a `creed:` manifest diagnostic

### Requirement: Diff is a preview at exit zero
`creed diff` SHALL print the same stable unified diff as `creed check` for the
same tree and SHALL exit `0` even when differences exist. Fatal setup errors
SHALL exit `2`.

#### Scenario: Changed or removed output
- Given modified or removed output that makes `creed check` exit `1`
- When `creed diff` runs with the same target
- Then the process exits `0`
- And stdout equals the diff printed by `creed check`

### Requirement: Check and Diff are non-mutating
`creed check` and `creed diff` SHALL NOT create output, repair drift, or
create/update `.creed/.outputs` ownership metadata.

#### Scenario: Non-mutation across each invocation
- Given fixture bytes and path existence snapshotted immediately before a command
- When `creed check` or `creed diff` completes
- Then every file path, file mode, symlink target and content hash is unchanged
- And no `.creed/.outputs` record was created or updated
