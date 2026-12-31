# Contributing to flightpath

Thanks for helping. Start with [the concepts](docs/concepts.md) and [how flightpath is put together](docs/architecture.md), and
then read the comment of the package that you want to change. [How it works, and why this way](docs/implementation-notes.md) says
what is easily broken. This page says what a change needs to be merged.

You need Go 1.27, `make` and a unix system (Linux, macOS or a BSD). InfiniBand and the taps of Ethernet are for Linux.

## Keep real data out

Captures of real machines hold names, addresses, serials and secrets. Don't put any into the code, the tests or the docs,
and don't attach it to an issue or a pull request. If you have to speak of a value, say where it is, what kind it is and its
length, and never the value.

## What flightpath expects of a change

A pull request is complete: it includes the tests for what it changes, and CI passes. How you write them is up to you.
[`CLAUDE.md`](CLAUDE.md) says what we ask of AI coding agents; take what helps. A few things have to be kept:

- **Figures.** Each figure, bound, formula and rate in `topology` has a proof on [its page](docs/math/figures.md) or a source that
  you have read, and a test that was not made from it. Cite papers and books, and don't add them.
- **Layers.** `layers_test.go` holds what each package may import, and a package that has no place there fails. Give a new
  one its place first.
- **What is public.** Programs import the packages that [docs/guides/embed.md](docs/guides/embed.md) lists, and parliament does. A
  change that breaks them says so. Everything else is under `internal/`.
- **What is not known.** What a real network does and nobody has shown goes into [docs/stand-ins.md](docs/stand-ins.md), and
  is never presented as known.
- **Input.** A BMC may hang, or answer without end or with nonsense. Every read has a limit.
- **Time.** Tests wait on events, never on time. What waits by the site's time asks `fabric.Clock`.
- **Code of others** keeps its header and its licence, and [NOTICE](NOTICE) names it. Of ibsim nothing is taken from a file
  that is under the GPL alone.
- **Form.** Plain ASCII, lines of at most 130 columns, and every `.go` file starts with `// SPDX-License-Identifier:
  Apache-2.0`. `make reference` writes `docs/reference` from the code, but for `contract.md`, `glossary.md` and `network-file.md`.

## Checks

```
make check          # all that CI runs but what needs other programs or a container, which it names at its end
```

CI also runs tests with a real OpenSM and builds [the image](docs/guides/container.md). [Development](docs/development.md) says
how to run the tests that need other programs, and `make help` lists all targets.

## Commits and pull requests

- Commit messages say what changed and why.
- Keep the repository self-contained: code, comments, docs and commit messages explain themselves rather than pointing at an
  outside document, ticket or planning note.
