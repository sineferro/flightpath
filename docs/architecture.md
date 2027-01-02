# Architecture

How flightpath is put together. [Concepts](concepts.md) says what the words mean, and [design decisions](design-decisions.md) why
it is built this way.

## The shape

```
   files of networks       another program
          |                       |
          v                       |
   internal/site                  |
   internal/api                   |
          |                       |
          +-------+---------------+                        files, or a site's cables
                  v                                                  |
               fabric      cables and power                          v
                  |                                              topology
      +-----------+--------------+                      rails  dragonfly  routes  cabling
      v           v              v                                   |
  internal/   internal/    nmxc/gpuid                                |
  ethernet    infiniband         |                                   v
      |        |  ibsim          |                            topology/report
      |        |  OpenSM         |                                   |
      v        v                 v                                   v
 network/ether  network/ib  network/nvlink                    a report, a plan
```

The left half runs networks. The right half works out what they are worth. It imports nothing of the left half.

## Layers

Imports go down only. `layers_test.go` has the table of what each package may import, and fails for a package that is not in it.
It is a test and not a rule of the linter, because the table is closed, and because it looks at files for other systems too. A new
package gets its place there first.

1. **The core.** `fabric` has cables, power and what may fail in a network. `internal/partition` has the members of partitions.
   They speak to nobody. `internal/held` is beside them: it starts every goroutine of the library, so that a panic ends one
   network and not the program.
2. **The figures.** `topology` works out from the cables what a network can carry. `topology/rails` judges and plans rails,
   `topology/dragonfly` does so for that shape, and `topology/routes` works out loads and deadlocks from the forwarding tables of
   a subnet manager. `topology/cabling` lays the cables of what was planned, port by port, and reads and writes the file of a
   network. `topology/report` puts all figures into one report, and holds the rule by which a network is scored against what it is
   meant to be. `topology/words` is how reports read. They start nothing, and know neither a site nor the rest of this module, but
   for `internal/union`, which keeps sets of numbers, and libhootl's `yamlfile`.
3. **Formats and engines.** `internal/ethernet/tunnel` is a format alone, and so is libhootl's `iblink`, which InfiniBand's
   cards speak too. `internal/infiniband` is the one package that runs programs, and `internal/ethernet` the one that opens taps.
   `internal/device` has the file that says how an image runs in QEMU, finds that QEMU, and makes its command line. It runs that
   QEMU too, with its ports as sockets to `internal/ethernet`, its console and its forwards, by libhootl's `qemu` packages.
4. **Views.** `internal/nmxc` and `internal/ufm` show a fabric, each in one protocol. They keep nothing, and do not know each
   other.
5. **Networks.** `network` runs one network, which may fail alone, and knows no kind of network. `network/ether`, `network/ib` and
   `network/nvlink` put one together each, with `internal/gate` for its API. Each has `Settings`, what a person may say of such a
   network, with what they are otherwise and the checks: the options of the program and the files of another both end there.
   Other programs import these, so none names who that is, and only `nvlink` brings gRPC.
6. **A run and its API.** `internal/site` has the networks of the files, with cables, power, acts at an instant, numbered events
   and snapshots of all of it. It knows no protocol. `internal/api` serves it, and decides nothing. libhootl's `operator` makes
   an API and its document of a table of calls, and its `eventlog`, `validity` and `duration` keep the events, why a run is not
   valid, and the form of a length of time. `api` gives that document to others.
7. **The program.** `internal/command` has the commands, and `main.go` calls it. libhootl's `program` is their frame. All that run
   a network do so in one way: `ethernet`, `infiniband` and `nvlink` are `serve` with one file.

## Rules that shape it

- **A fact has one owner.** The cables and the power are `internal/site`'s, or those of the program that has the networks inside.
  A view reads them and keeps no copy that it calls the truth.
- **A vendor's words stay in one package.** Only `internal/nmxc` and `internal/ufm` know what NVIDIA calls things.
- **Who has the networks inside imports flightpath, never the other way.** No package here knows such a program.
- **What is public is for other programs**, and may change with any release until v1. A package is under `internal/` unless a
  program that embeds networks needs it. [The guide for programs](guides/embed.md) lists the public ones, and a test holds that
  list to the code.
- **Real programs are asked, not copied.** LIDs, routes and the states of ports are OpenSM's. Flightpath reads them.
- **Arithmetic is exact.** Figures are whole fractions, never floating point, so that two bounds that are equal are equal.
- **A figure has a proof or a source.** What is not proved is given as two bounds, or as an error. See [the
  figures](math/figures.md).
