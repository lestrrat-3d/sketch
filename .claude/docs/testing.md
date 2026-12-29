# Testing

Read before adding, renaming or removing a test, a `testdata/` fixture or an example.

## Private test checkout

Tests live in private `lestrrat-3d/sketch-test`, at the same relative paths as in this repo.
`*_test.go` and `testdata/` are gitignored here, except `examples/*_test.go`.
`.github/private-tests-ref` pins the sketch-test revision CI uses.

To run tests locally, from the repo root:

```sh
gh repo clone lestrrat-3d/sketch-test .tmp/sketch-test
git -C .tmp/sketch-test checkout --detach "$(cat .github/private-tests-ref)"
git -C .tmp/sketch-test archive HEAD | tar -x -C .
```

- Extraction overwrites files at the same paths.
- Edit tests in a `sketch-test` worktree, commit and push there, then bump `.github/private-tests-ref` in the sketch change.
- NEVER commit a test file here. Gitignore blocks it → leave it blocked.

## Running a test commit on public runners

`.github/workflows/private-run.yml` runs one pushed `sketch-test` commit against `main`, without spending private Actions
minutes.

```sh
gh workflow run private-run.yml --ref main -f sketch_test_ref=<40-char SHA> -f job=test   # or test-race, bench
```

- The commit must be on a `sketch-test` branch; that branch MUST carry no workflow YAML.
- Narrow the run with `.measure/run` (one `-run` or `-bench` pattern) and `.measure/packages` (one `./path` pattern per
  line), committed on that branch.
- Logs are public. A passing run prints elapsed seconds and test counts or benchmark averages; a failing one prints
  only that it failed. To see why, run locally.
- The job uses the `private-run` environment, limited to `main` in the repository settings, and its secret
  `PRIVATE_RUN_APP_PRIVATE_KEY`. It refuses re-runs and debug logging.
- NEVER add output, artifacts, caches or summaries derived from the private tree, or private names in the workflow, its
  inputs or its PRs.

## CI

- Jobs `lint`, `test`, `verify` and proofs `trace` run `.github/actions/private-tests` before use of tests.
  `lint` needs the overlay or `unused` flags helpers only tests call.
  `verify` needs it or `go mod tidy` drops testify.
- Needs repo variable `SKETCH_TEST_APP_ID` and secret `SKETCH_TEST_APP_PRIVATE_KEY` (GitHub App with read access to `sketch-test`).
- `release.yml` passes secrets to CI via `secrets: inherit`.
- Fork PRs cannot read private tests → the overlay step fails by design.

## What stays public

- `examples/*_test.go` stay: living docs, and `internal/cmd/genreadme` embeds code from them.
- Examples MUST import only public API (`sketch`, `geom`, `units`). NEVER depend on private test helpers or `testdata/`.
- `sketchtest/` non-test files stay: public assertion helpers for consumers. Only its `*_test.go` moved.
