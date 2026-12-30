# Development

How flightpath is laid out and tested, for someone who wants to change it. [Architecture](architecture.md) has the layers. What a
change has to meet is in [CONTRIBUTING.md](../CONTRIBUTING.md), and [CLAUDE.md](../CLAUDE.md) holds the full list.

You need Go 1.27, `make`, git, and Linux, macOS or a BSD. InfiniBand and the taps of Ethernet are for Linux.

## Packages

`go list -f '{{.ImportPath}}: {{.Doc}}' ./...` prints every package with its purpose. The ones to meet first:

- `internal/command`: the commands and their options. `main.go` only calls it. Most tests that start the whole program are here.
- `fabric`: the cables and the power, which every network reads.
- `internal/ethernet`, `internal/infiniband`, `internal/nmxc`, `internal/ufm`: what each network does.
- `network` and the packages below it: a network inside another program. `examples/embed` is the smallest use.
- `internal/site`, `internal/api`: the cables and the power of a run, and their API.
- `topology` and the packages below it: the figures. Read [their pages](math/figures.md) beside the code.

For tests alone there is `internal/standin`, which stands in for a BMC and for what a program waits for.

The frames of the command line and of the operator API, the reading of YAML files and the check that holds `docs/reference` to the
code are packages of [libhootl](https://github.com/sineferro/libhootl).

## Make targets

`make help` lists them. `make build` writes `./flightpath`. `make check` runs what needs nothing else: the build, lint, the
systems that it is built for, SPDX headers, the generated code, the tests, and the tests under the race detector.

## Tests on real programs

Some tests run real programs. `go test` skips them unless variables name those programs. Each value is a whole path:

| Tests | Variables |
|---|---|
| `make infiniband` | `FLIGHTPATH_IBSIM`, `FLIGHTPATH_UMAD2SIM`, `FLIGHTPATH_OPENSM`, `FLIGHTPATH_IBLINKINFO`, `FLIGHTPATH_SMPQUERY`, `FLIGHTPATH_SAQUERY` |
| `make opensm`, which has `topology/routes` read the tables of new runs of OpenSM | `FLIGHTPATH_IBSIM`, `FLIGHTPATH_UMAD2SIM`, `FLIGHTPATH_OPENSM`, `FLIGHTPATH_IBNETDISCOVER`, `FLIGHTPATH_SAQUERY` |
| `make test-image` | None. It needs BuildKit, by docker or nerdctl |

`make ibsim` builds ibsim with the patches into `local/ibsim`. The tests of cards and of long answers need that one. The test of a
tap makes one in a network namespace of its own, and is skipped where the system does not allow that.

## How the figures are tested

A figure can be wrong in a way that looks right, so each is checked by something that was not made from it:

- **An oracle**: a slow and simple calculation of the same, over all cases that are small enough. The files `oracle_test.go` and
  `exact_test.go` have them.
- **The theorem**: random networks are held to what the proof claims, in `theorem_test.go`.
- **Published numbers**, in `examples_test.go`, each with its source.
- **Real programs**: OpenSM's own tables, kept in `testdata`.

[The table of figures](math/figures.md) names the source and the test of each. `docs_test.go` fails if a page cites a source that
[the list](math/sources.md) does not have, or if a test that a page names is gone.

## Generated files

A test compares each with the code. Read the difference before you keep it.

| What | Command |
|---|---|
| The pages and API documents in `docs/reference`, but for [contract.md](reference/contract.md), [credits.md](reference/credits.md), [glossary.md](reference/glossary.md) and [network-file.md](reference/network-file.md), which people write | `make reference` |
| The Go code of the NMX-C protocol | `make generate` |
| The figures in [what a network is worth](guides/fabric-report.md) and [making a network](guides/cabling.md) | By hand. A test runs every command that these pages show |

## Fuzz targets

`make fuzz` runs each for `FUZZTIME`, 30 seconds unless you say otherwise. The tests run only the seeds.

## CI and releases

CI lints every push, and runs `scripts/test-image-names.sh`. On every pull request and every push to `main` it runs the tests,
also on a real OpenSM (`unit.yml`), the race detector (`race.yml`), and the build of each system, of the programs of a release and
of the image (`build.yml`). On a pull request the job `full suite` passes only when all three do.

A release starts with a pushed tag, `vX.Y.Z`. `release.yml` runs no test again, but refuses unless the tagged commit is on `main`
and all four workflows passed there. It puts the programs, an SBOM and the licences of what they hold, and the checksums on a
draft release, which somebody then publishes by hand. It builds the image and fetches its source too and pushes neither, so that
what can fail in that fails before there is a draft. A run that failed can be run again. A tag such as `vX.Y.Z-rc.1` rehearses it
on a draft that is marked as a pre-release. Publish that draft too to rehearse the image. Push the tag once `main` has passed:
Go's module proxy keeps a version from the first time that it is asked for.

When the release is published, `container.yml` builds the image from the tag and the release's own program, checks it, and pushes
it to `ghcr.io/sineferro/flightpath` under the release's tag, and before it the source of its Debian packages, under the same tag
with `-source` after it. `scripts/release-image.sh` does that. The workflow then attests the image, which GitHub keeps, and puts
`latest` on the same digest if GitHub calls that release the latest: so not for a pre-release, nor for a repair of an older line,
which is published with "Set as the latest release" cleared. The source gets no `latest`. A release's image is pushed once. Run
the workflow by hand, on `main`, for a release that has none, or whose run failed: an image that is there is left as it is, and
only what is missing is done. `scripts/image-names.sh` decides that. Nothing else pushes an image, and nothing of ours relies on
`latest`: files that a program or a lab reads name a release.

`scripts/check-release-binary.sh` refuses a program that links a module which `scripts/release-modules.txt` does not list. A new
dependency gets its line there, after somebody has looked at its licence.

### The projects around it

Two workflows try the latest release of a project that uses this one with the change at hand: on every pull request, on every push
to `main` and by hand. A change may break such a project on purpose, so they are no part of `full suite` and no release waits for
them. Red says what the next release of that project must change. Each runs a script, to which you can give any source of the
project, as a clone beside this one:

| Workflow | Script | What it does |
|---|---|---|
| `parliament.yml` | `scripts/check-parliament.sh ../parliament` | Builds and vets parliament on this module, by a workspace, and runs the tests of its packages that import it |
| `cuckoo.yml` | `scripts/check-cuckoo.sh ../cuckoo` | Has cuckoo's card at a cable of `flightpath ethernet`, which is pulled and put back. The datagrams of InfiniBand have to be the same on both sides |

### Before the first release

These are settings of the repository on GitHub, or can only be seen there, so nothing in the code holds them:

- [ ] Private vulnerability reporting is on, as [SECURITY.md](../SECURITY.md) sends people there.
- [ ] The rules for `main` require the jobs `full suite` and `lint`, as the first does not include the second, and a review by a
  code owner.
- [ ] A rule for tags `v*` lets nobody move or delete one.
- [ ] A rehearsal, `vX.Y.Z-rc.1`, went through all of `release.yml`, was published, and went through `container.yml`.
- [ ] After it `docker pull ghcr.io/sineferro/flightpath:vX.Y.Z-rc.1` works on a computer that is not logged in. If it does not,
  make the package public in its settings.
- [ ] `flightpath version` in that image, and in the program for your computer, prints the tag and the commit without `-dirty`.
- [ ] What a user would check holds: `sha256sum --check --ignore-missing SHA256SUMS`, and `gh attestation verify FILE --repo
  sineferro/flightpath` for a program.
