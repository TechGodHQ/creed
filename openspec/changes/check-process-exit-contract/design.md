# Design: Check process-exit contract regression coverage

## Context

`main.go` maps an error implementing `ExitCode() int` to that code and every
other error to exit `2`. `cmd/gen/runtime.go` defines `diffExitStatus` with exit
`1`; `cmd/gen/handlers.go` returns it from `runCheck` when
`result.HasDifferences()` and returns nil from `runDiff` after printing the same
stable unified diff. `internal/service/service.go` documents Check as the
CI-oriented drift gate and Diff as a preview. Existing command tests run Cobra
in process, so they never observe process exit codes or true fixture
non-mutation.

## Decisions

### Build the real binary once

The test builds the CLI once per `TestCLIProcessExitContract` run with
`go build -o <t.TempDir()>/creed .`. A single build keeps the runtime bounded and
ensures every case exercises the actual `main.go` exit mapping rather than an
in-process approximation.

### Isolated synthetic fixtures

Each case creates its project under `t.TempDir()` with a local `.creed`
manifest, one config file and one enabled `claude` target, plus a separate
fixture HOME and TMPDIR. The CLI child env contains only HOME, XDG config/cache,
TMPDIR, PATH and `NO_COLOR`; no remote sources, real user HOME, production
configuration, tokens or credentials are used.

### Exit-code cases

- `check` on synchronized output: exit `0`, quiet.
- `check` on modified output: exit `1`, printed unified diff with `--- a/` and
  `+++ b/` markers.
- `check` on removed expected output: exit `1`, creation diff (`--- /dev/null`).
- `check` with a missing manifest: exit `2`, stderr `creed: ... manifest ...`,
  nothing on stdout.
- `check` with a malformed manifest: exit `2`, stderr `creed: ... manifest ...`,
  nothing on stdout.

### Paired Diff preview cases

For changed and removed output, `diff` must exit `0` and print exactly the same
stable diff as `check` produced for the same tree. This pins the current preview
contract and documents the COD-384 historical difference (its acceptance text
said `diff` exits `1`) without changing behavior to satisfy it.

### Non-mutation snapshots

Before and after every `check`/`diff` invocation the test walks the project
tree recording relative path existence, directory/file modes, symlink targets
and SHA-256 content hashes. Equality proves the command did not write output,
repair drift, or create/update `.creed/.outputs/<target>.json`. No test-induced
dirty fixtures are expected; the fixture root is disposable.

## Alternatives considered

- In-process `rootCmd.Execute()` assertions: rejected because they do not
  observe numeric process exits or `main.go`'s mapping.
- `go run .` per case: rejected as slower and less deterministic than one build.
- Changing Diff to exit `1` for historical consistency: rejected; the ticket
  requires preserving the current documented preview contract and explicitly
  exposing the discrepancy instead.
