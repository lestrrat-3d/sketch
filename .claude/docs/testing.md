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
