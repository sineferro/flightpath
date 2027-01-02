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

`make help` lists them. `make build` writes `./flightpath`. `make check` runs what CI does but for what needs other
programs, a container or another project, and names that at its end. It is the build, lint, the systems that it is built for, SPDX
headers, the generated code, the tests, also under the race detector, and the programs of a release. It runs every test again.
`make check -j2` runs two of these parts at a time.

## Tests on real programs

Some tests run real programs. `go test` skips them unless variables name those programs. Each value is a whole path:

| Tests | Variables |
|---|---|
| `make infiniband` | `FLIGHTPATH_IBSIM`, `FLIGHTPATH_UMAD2SIM`, `FLIGHTPATH_OPENSM`, `FLIGHTPATH_IBLINKINFO`, `FLIGHTPATH_SMPQUERY`, `FLIGHTPATH_SAQUERY` |
| `make opensm`, which has `topology/routes` read the tables of new runs of OpenSM | `FLIGHTPATH_IBSIM`, `FLIGHTPATH_UMAD2SIM`, `FLIGHTPATH_OPENSM`, `FLIGHTPATH_IBNETDISCOVER`, `FLIGHTPATH_SAQUERY` |
| `make device` | `FLIGHTPATH_QEMU`, to use that QEMU and not fetch one |
| `make test-image` | None. It needs BuildKit, by docker or nerdctl |

`make ibsim` builds ibsim with the patches into `local/ibsim`. The tests of cards and of long answers need that one. The test of a
tap makes one in a network namespace of its own, and is skipped where the system does not allow that.

`make device` runs a small Linux guest in QEMU as a switch between two of flightpath's switches: hosts reach each other through
it, a pulled cable and power show on both sides, and what the guest wrote is there again. `scripts/check-device.sh` fetches the
guest's kernel, modules and BusyBox, and the project's QEMU build, each pinned by sha256, and builds the guest in
`local/device`. It needs `ar`, `zstd`, `xz` and mtools, and an x86-64 Linux. It runs with KVM where `/dev/kvm` can be opened and
else emulated. `NOKVM=1` takes KVM away in a user namespace, to try the other. The test is skipped without this script.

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

`ci.yml` runs on every pull request, on every push to `main` and by hand. Its last job, `ci`, passes only if every other did, and
is the one that branch protection requires. The name of each other begins with its group: `lint` runs no program of the project,
`unit` has the Go tests, and `functional` runs what is built:

- `lint`: `make lint test-image-names generated cross`
- `unit / tests`: `make test`
- `unit / race`: `make race`
- each job that runs tests keeps their events (`JSONDIR`) as `timings-JOB`, from which `ci` records where the time went
- `functional / e2e, release`: the programs of a release, the tests on a real OpenSM (`make ibsim infiniband`), and the image
- `functional / devices`: `make device`

A release starts with a pushed tag, `vX.Y.Z`. `release.yml` runs no test again, but refuses unless the tagged commit is on `main`
and `ci` passed there. It puts the programs, an SBOM and the licences of what they hold, and the checksums on a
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

`go tool release check`, a tool of [libhootl](https://github.com/sineferro/libhootl/blob/main/docs/guides/release.md), refuses a
program that links a module which `scripts/release-modules.txt` does not list, and a list with a module that is not linked. A new
dependency gets its line there, after somebody has looked at its licence. `TestReleaseBinary` fails otherwise.
`scripts/version.sh`, which gives the version, runs a script of libhootl. Both are of the version that `go.mod` names.

### The projects around it

`integration.yml` tries the latest releases of the projects that use this one with the change at hand: on every pull request, at
each push to `main` and by hand. A change may break such a project on purpose, so branch protection does not require it and no
release waits for it. Red says what the next release of that project must change. Each project has a job of its own, named by
it, and neither ends the other. Each job runs a script, to which you can give any source of the project, as a clone beside this
one:

| Script | What it does |
|---|---|
| `scripts/check-parliament.sh ../parliament` | Builds and vets parliament on this module, by a workspace, and runs the tests of its packages that import it |
| `scripts/check-cuckoo.sh ../cuckoo` | Runs cuckoo's own `scripts/check-flightpath.sh`: a card at a cable of `flightpath ethernet`, and one of `flightpath infiniband`, each pulled and put back. Without `FLIGHTPATH_IBSIM`, `FLIGHTPATH_UMAD2SIM` and `FLIGHTPATH_OPENSM` it says `NOT RUN` of the second |

### Before the first release

These are settings of the repository on GitHub, or can only be seen there, so nothing in the code holds them:

- [ ] Private vulnerability reporting is on, as [SECURITY.md](../SECURITY.md) sends people there.
- [ ] The rules for `main` require the job `ci`, and a review by a code owner.
- [ ] A rule for tags `v*` lets nobody move or delete one.
- [ ] A rehearsal, `vX.Y.Z-rc.1`, went through all of `release.yml`, was published, and went through `container.yml`.
- [ ] After it `docker pull ghcr.io/sineferro/flightpath:vX.Y.Z-rc.1` works on a computer that is not logged in. If it does not,
  make the package public in its settings.
- [ ] `flightpath version` in that image, and in the program for your computer, prints the tag and the commit without `-dirty`.
- [ ] What a user would check holds: `sha256sum --check --ignore-missing SHA256SUMS`, and `gh attestation verify FILE --repo
  sineferro/flightpath` for a program.
