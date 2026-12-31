<!-- Generated from the code by make reference. Do not edit. -->

# Exit codes

A command's exit code says how its run ended. Codes 0 to 5 mean the same for every command: 0 success, 1 findings in what
the run examined, 2 a usage error, a wrong file or address among them, 3 what the command asks unreachable, 4 a refusal on a
safety rule, 5 an internal error. 130 is a command that a signal ended. Codes from 10 are each command's own. A command's
`--help` lists the same codes.

## `flightpath completion`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |

## `flightpath completion bash`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |

## `flightpath completion fish`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |

## `flightpath completion zsh`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |

## `flightpath ethernet`

| Code | Meaning |
| ---- | ------- |
| 0 | stopped by a signal |
| 2 | usage error: a bad flag, file or address, or a network without what a flag names |
| 4 | refused: the file of a token, a key or the BMCs is open to its group or others |
| 5 | internal error |
| 10 | a network did not come up, or what serves it ended by itself |

## `flightpath ethernet-ports`

| Code | Meaning |
| ---- | ------- |
| 0 | stopped by a signal |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |
| 10 | a network did not come up, or what serves it ended by itself |

## `flightpath infiniband`

| Code | Meaning |
| ---- | ------- |
| 0 | stopped by a signal |
| 2 | usage error: a bad flag, file or address, or a network without what a flag names |
| 4 | refused: the file of a token, a key or the BMCs is open to its group or others |
| 5 | internal error |
| 10 | a network did not come up, or what serves it ended by itself |

## `flightpath make`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag, or no such network |
| 4 | refused: the roost has a network of the name |
| 5 | internal error |

## `flightpath measure-limit`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 1 | it holds not even the lowest limit |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |

## `flightpath nvlink`

| Code | Meaning |
| ---- | ------- |
| 0 | stopped by a signal |
| 2 | usage error: a bad flag, file or address, or a network without what a flag names |
| 4 | refused: the file of a token, a key or the BMCs is open to its group or others |
| 5 | internal error |
| 10 | a network did not come up, or what serves it ended by itself |

## `flightpath report`

| Code | Meaning |
| ---- | ------- |
| 0 | the network is as intended, within its tolerance, or somebody has accepted it |
| 1 | it is not, or it cannot be told |
| 2 | usage error: a bad flag, or a file that is not there or is broken |
| 5 | internal error |

## `flightpath serve`

| Code | Meaning |
| ---- | ------- |
| 0 | stopped by a signal |
| 2 | usage error: a bad flag, file or address, or a network without what a flag names |
| 4 | refused: the file of a token, a key or the BMCs is open to its group or others |
| 5 | internal error |
| 10 | a network did not come up, or what serves it ended by itself |

## `flightpath version`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |
