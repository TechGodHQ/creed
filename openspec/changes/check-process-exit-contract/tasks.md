# Implementation tasks

- [x] Add root-package `main_exit_test.go` building the real CLI once into a test-owned temp dir.
- [x] Cover Check exit `0` on synchronized output.
- [x] Cover Check exit `1` and printed diff on modified and removed output.
- [x] Cover Check exit `2` and stderr diagnostics on missing and malformed manifest.
- [x] Cover paired Diff preview exit `0` with the same stable diff as Check.
- [x] Snapshot fixture bytes/path existence and `.creed/.outputs` before/after every Check and Diff invocation.
- [x] Add the README exit-contract table and record the COD-384 historical discrepancy.
- [x] Run the targeted test, build, full race suite, vet, gofmt, generated check and diff check.
