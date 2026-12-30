# flightpath

Flightpath runs the networks between simulated machines, by itself or inside a program such as
[parliament](https://github.com/sineferro/parliament), and works out what a network is worth. Module
`github.com/sineferro/flightpath`, Go 1.27, unix only (Linux, macOS, the BSDs). Windows is out of scope and settled: no Windows
code paths, shims, CI, install notes or review findings.

Read `docs/concepts.md` first, then `docs/architecture.md` and the package comment of the package you are changing.
`CONTRIBUTING.md` is the human version of the rules below. Rules for this machine alone, if any, are in `CLAUDE.local.md`
(git-ignored); read it too when it exists.

## What must hold

- **One fact has one owner.** In the program `internal/site` holds the cables and what is up, in a `fabric.Cables`. Inside another
  program they are that program's, and flightpath reads them. What nothing else holds, as partitions, is flightpath's in both.
- **One way to run a network.** `ethernet`, `infiniband` and `nvlink` are `serve` with one file and the options of one kind.
- **Layers.** Imports go down only, and `layers_test.go` holds them to it. A new package gets its place there first.
- **Public is for other programs**, and may change with any release until v1. A package is under `internal/` unless parliament or
  another program that embeds networks needs it, by itself or for a type that one of those shows. `docs/guides/embed.md` lists the
  public ones, and a test holds that to the code.
- **Flightpath needs no parliament.** Parliament imports packages of this module and runs the networks in its own process, and
  nothing here imports one of parliament's.
- **A vendor's protocol**, and what it calls things, stays in its own package, as `internal/nmxc` and `internal/ufm`.
  `internal/ethernet` and `internal/infiniband/wire` know no vendor and no product.
- **OpenSM runs unchanged.** LIDs, routes, port states and the ports' tables are its own: read them, never work them out. ibsim
  runs with the patches of `third_party/ibsim`, or without, where it does what it can.
- **What a real network does and nobody has shown** is in `docs/stand-ins.md`, never presented as known.

## Figures (hard rules)

`topology` and the packages below it claim something about real networks. Read the `add-figure` skill before you change one.

- Every figure, bound, formula and rate has a proof on its page in `docs/math/`, or a source that somebody opened and read, and
  mostly both. What is ours is called ours, with what is close to it in print. Never cite from memory.
- What is not proved is two bounds or an error, never an estimate that looks exact. Arithmetic is in whole fractions.
- Each is tested by something that was not made from it.
- A claim about a real network is one that a measurement could refute, and `docs/math/predictions.md` says which.
- Papers and books are cited and never committed, with a sentence quoted at most.

## Data and licences

- Data of real units and sites never enters this repository, its issues or its tests. Describe a value by where it is, its kind
  and its length.
- A login goes to the BMC that it is for, and never into an error or a log.
- `internal/nmxc/pb/nmx_c.proto` is NVIDIA's, under the same licence, and stays as it is there. The patches to ibsim are under its
  OpenIB.org BSD license, and nothing is taken from a file that is under the GPL alone. Other code that is taken keeps its header,
  changes to it are marked, and `NOTICE` names it.
- The frame of the command line and of the operator API, the reading of YAML files, the check of `docs/reference` and the rule of
  who may read a secret's file are [libhootl](https://github.com/sineferro/libhootl)'s. A mend to one of them is made there.
- Agents push or change a remote only when the user asks.

## Verify by exit code

Judge every check by its exit code under `set -euo pipefail`. Never grep output for "PASS" or "ok".

```
make lint spdx generated                     # gofmt, go vet and golangci-lint are in lint
go test $PKGS                                # each changed package and those that import it
go test -race $PKGS                          # where the change touches concurrency
```

- `make check` is all that needs no other program, with every system that it is built for: before a merge.
- `docs/development.md` has the tests on real programs, and the files that are generated.
- Fuzz only the targets whose code changed: `go test -run '^$' -fuzz '^FuzzX$' <pkg>`.
- A flaky test is a bug. Fix it, and prove the fix with `-count=500` on that test alone (`-run`).
- Report exit codes, not "green". Whoever merges reruns the checks.

## Code standards

- Tight code: no slop, no API without a caller, no knob nothing sets.
- Standard library first, then the de facto library for the job: Cobra, huma, gRPC, `log/slog`, libhootl. A new module
  gets its line in `scripts/release-modules.txt`.
- What waits by the site's time asks `fabric.Clock`. Sockets, programs and other computers go by the real one.
- Exit codes are those of tyto: 0 to 5 mean the same in every command, and a command's own begin at 10. Each is in the command's
  help.
- Nothing outside `internal/command` and `internal/held` has a `go` statement, a `sync.WaitGroup`, an `AfterFunc` or an exit, but
  for `main.go`, the example and `internal/standin`. A goroutine that has a lock while it calls anything unlocks it by `defer`,
  or a panic there would leave the rest waiting.
- A BMC may hang, or answer without end or with nonsense: every read has a limit, no request waits for a BMC, and
  `docs/bounds.md` lists each limit.
- Comments are rare and say why, never how. Doc comments state the contract of an exported item, and of a figure its source.
- Plain ASCII in code, comments and docs unless the character is test data. Lines at most 130 columns (tab width 4). Every `.go`
  file starts with `// SPDX-License-Identifier: Apache-2.0`.
- The root holds `main.go` and the tests of the whole tree, and no other Go file.

## Test standards

- Tests first: write the cases, see them fail, then implement.
- Every behaviour has a test that fails when it breaks. No near-duplicates, and none that passes on a stub's zero values.
- The tests of `x.go` are in `x_test.go`, or `x_<aspect>_test.go`, but for shared helpers and tests of a whole package.
- Wait on events, never on time.
- Parsers, decoders and guards have native fuzz targets seeded from their table cases.

## Commits

- The repository is self-contained. Code, comments, docs, file names and commit messages never cite private documents, decision
  numbers, planning phases or PR numbers. Published papers are cited by `docs/math/sources.md`.
- Stage explicit paths. Never `git add -A`, `git add .` or `commit -a`.
- One change per commit, its message saying what changed and why.

## Working with agents

- An agent works in its own scratch clone, never in this checkout, and stops only the processes that it started, by PID.
- Brief an agent fully: it knows only its prompt. Give it these rules, the scratch directory, the packages it owns and the checks
  it must pass.
- Never trust an agent's "green": rerun its checks by exit code.
- A skill in `.claude/skills` is short: when to use it in one sentence, then commands and traps. It links to these rules and the
  docs instead of repeating them. After a change run every command that it shows.
- Depth scales with the change: a doc tweak needs only the checks; contained logic needs tests first and one review; a parser,
  concurrency and a figure get tests first, fuzz targets and an adversarial review. A figure's reviewer re-derives the proof.
