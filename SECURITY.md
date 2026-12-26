# Security

## Reporting

Report a vulnerability privately, through GitHub's private vulnerability reporting: "Report a vulnerability" on the
repository's Security tab. Please do not open a public issue for one.

## Supported versions

Only the latest release is supported. A fix goes into the next release.

## Scope

Flightpath simulates networks for labs and CI. It is not meant to be exposed to untrusted networks. Whoever has the token of
its API can break the simulated networks, as that is what it is for.

These are vulnerabilities:

- A call to the API that is answered without the token, or an API whose TLS options check a client less than their text
  says.
- The token, or the login of a BMC, in an error or a log, or sent to another address than the one that it was given for.
- A BMC that malfunctions and hangs flightpath or exhausts its memory: huge or endless answers, or nonsense.

These are not:

- What a guest can do to the simulated fabric that its card is on. [Flightpath trusts it](docs/guides/infiniband.md).
- What a stand-in lacks in comparison with the software of a real network. [Stand-ins](docs/stand-ins.md) lists what is
  known of it.

A fault in OpenSM or ibsim itself is for those projects, if it is there without [the
patches](docs/guides/infiniband.md#ibsim-with-patches) too.
