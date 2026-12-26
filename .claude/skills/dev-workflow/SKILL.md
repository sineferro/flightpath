---
name: dev-workflow
description: Use when changing flightpath's Go code, its tests, its generated references, or a package that other programs import.
---

# Make a change in flightpath

`CLAUDE.md` holds the rules and the checks. This is the order to work in, and where a change reaches.

## Work in this order

1. Read the package comment of the package you change, and its place in `docs/architecture.md`.
2. Write the tests and see each fail on an assertion, not on the build.
3. Implement until they pass.
4. Run `make reference` or `make generate` if the change moves what they write. Read the difference.
5. Run the checks of `CLAUDE.md` on the changed packages and on those that import them.

## Where a change reaches

- A new package or import: the table in `layers_test.go` first. A public package also gets its row in `docs/guides/embed.md`.
- An option of a command: `internal/command`, then `make reference`.
- A call of an API: its entry in the table of calls (`internal/api/calls.go`, `internal/ufm`), then `make reference`. Parliament
  has the calls of `internal/api` too, by code of its own, and a test there compares the documents: say what it has to change.
- `operator` and `program`: parliament makes its own API and its own command line with them, so its references may change too.
- A key of a network's file: `topology/cabling/file.go` and `docs/reference/network-file.md`.
- A limit: `docs/bounds.md`.
- What is assumed of a real network: `docs/stand-ins.md`.
- A figure, a bound or a formula: the `add-figure` skill.
- A dependency: `scripts/release-modules.txt`, and `NOTICE` if code was taken.

## With parliament

Flightpath runs without parliament, and parliament has these networks inside. To try a change against it, join the two
checkouts in a workspace outside both:

```
mkdir <scratch>/ws && cd <scratch>/ws && go work init <flightpath checkout> <parliament checkout>
export GOWORK=<scratch>/ws/go.work
cd <parliament checkout> && go build ./... && go vet ./... && go test ./...
```

Do not commit the `go.work`.

Nothing here may need parliament, neither the code nor a test.

## Tests that need more

- `docs/development.md` names the programs and variables for the tests on a real OpenSM and ibsim. Run
  `make infiniband` after a change to `internal/infiniband`, `internal/ufm` or `third_party/ibsim`.
- Keep `TMPDIR` short: some tests open unix sockets under it.
- A flake is fixed, not rerun. Prove the fix with `-count=500 -run '^TestName$'`.
