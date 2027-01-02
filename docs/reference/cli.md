<!-- Generated from the code by make reference. Do not edit. -->

# Command line

What each command says with `--help`.

## `flightpath`

```text
Flightpath runs the networks between simulated machines, and works out what a network is worth.

serve runs networks from their files, with an API that pulls cables, switches power and makes faults. ethernet, infiniband and
nvlink do the same for one network of that kind, with the options of that kind alone. ethernet-ports carries the Ethernet of
hosts on another computer to it. measure-limit finds how much cables may carry here at most. make writes the file of a network,
and report says what one is worth and what is cabled wrong.

All of these are off unless set. Nothing is sent to anybody without them.
  FLIGHTPATH_TELL        the URL that is told how the program ended, http:// only for a loopback address
  FLIGHTPATH_TELL_TOKEN  the bearer token for it
  FLIGHTPATH_TELL_CA     a PEM file to trust for that URL, in place of what the system trusts
  FLIGHTPATH_SENTRY_DSN  the DSN of a Sentry, which gets crashes and internal errors, without their words
  FLIGHTPATH_SENTRY_ENVIRONMENT  program, lab or test
  FLIGHTPATH_PROFILES    yes: Go's profiles at /debug/pprof/ of the operator API, for its full token alone
Behind another init in a container (docker run --init, a shell) nobody is told: leave that init out.

Usage:
  flightpath [flags]
  flightpath [command]

Available Commands:
  completion     Generate the autocompletion script for bash, zsh or fish
  ethernet       Run the Ethernet of a file, with an API that drives it
  ethernet-ports Carry hosts' ports on this computer to a flightpath ethernet elsewhere, until SIGINT, SIGTERM or SIGHUP
  infiniband     Run the InfiniBand fabric of a file, with an API that drives it
  make           Make a network with every cable from a few parameters
  measure-limit  Find a limit for cables that this computer holds
  nvlink         Run the NVLink domain of a file, with an API that drives it
  report         Report what a network is worth, and what is cabled wrong
  serve          Run networks from their files, with an API that drives them
  version        Print the version of this build

Flags:
  -h, --help[=true|false]      help for flightpath
      --version[=true|false]   print the version of this build

Use "flightpath [command] --help" for more information about a command.
```

## `flightpath completion`

```text
Generate the autocompletion script for bash, zsh or fish.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  flightpath completion [flags]
  flightpath completion [command]

Available Commands:
  bash        Generate the autocompletion script for bash
  fish        Generate the autocompletion script for fish
  zsh         Generate the autocompletion script for zsh

Flags:
  -h, --help[=true|false]   help for completion

Use "flightpath completion [command] --help" for more information about a command.
```

## `flightpath completion bash`

```text
Generate the autocompletion script for bash.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  flightpath completion bash [flags]

Flags:
  -h, --help[=true|false]   help for bash
```

## `flightpath completion fish`

```text
Generate the autocompletion script for fish.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  flightpath completion fish [flags]

Flags:
  -h, --help[=true|false]   help for fish
```

## `flightpath completion zsh`

```text
Generate the autocompletion script for zsh.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  flightpath completion zsh [flags]

Flags:
  -h, --help[=true|false]   help for zsh
```

## `flightpath ethernet`

```text
Run the network of a file, one that flightpath make writes or one of yours, and serve an operator API that pulls
cables, switches power, makes faults, and saves and restores all of it, until SIGINT, SIGTERM or SIGHUP. It does what
flightpath serve does, and that runs several networks at once.

--tap and --sockets say which ports are the hosts', and where the frames of each come from: in host-%n/eth0=sw%n each letter after
a % stands for the same text on both sides. Both may be given, and more than once. The first --tap that names a port counts, then
the first --sockets, --udp and --remote. If none is given each port has a pair of sockets, sockets/HOST-PORT.sw and .vm in the
directory of the network. --uplink is the way out of the network, for one port of a switch that has no cable.

--remote says which ports are on other computers or in other pods, where flightpath ethernet-ports has them and comes to the
address of --remote-listen. One that is not there yet, or no more, is as a host that is off. Who can send to that address can be
any of these hosts: it is for a network that is trusted.

--device has an enclosure of the file, a switch or a host, run in QEMU by a file of kind Device, in place of what the network
would have made of it: swp1 of a switch, and eth0 of a host, is the first card of its ports. With letters as --tap has them one
of it names several. Its disk and its console are in the directory of the network, as devices and console.

In the line on stdout neighbours is the file of what each switch hears by LLDP, and listen the address for the ports on other
computers. It needs no rights.

Exit codes:
  0   stopped by a signal
  2   usage error: a bad flag, file or address, or a network without what a flag names
  4   refused: the file of a token, a key or the BMCs is open to its group or others
  5   internal error
  10  a network did not come up, or what serves it ended by itself

Usage:
  flightpath ethernet FILE [flags]

Flags:
      --cert string                   the file of the certificate of the operator API, PEM, with those that lead to its root
      --check[=true|false]            do all that comes before the networks start, print what the devices would be, and start nothing
      --client-ca string              the file of the CA that signs the clients' certificates, PEM. Without it a client needs none
      --device stringArray            ENCLOSURE=FILE: an enclosure that QEMU runs, as the file of the device says (default [])
      --dir string                    the directory of the token and of a directory for each network, of one process at a time (required)
      --driven[=true|false]           a parent sets the facts, by facts/set of the API, and the acts on cables and power are refused
      --fresh[=true|false]            begin anew: all cables in, power everywhere and no partitions. It erases what flightpath wrote in the directories of these networks, and no other file
      --graphql[=true|false]          answer questions in GraphQL about what hangs on what (default true)
  -h, --help[=true|false]             help for ethernet
      --insecure-files[=true|false]   take the files of tokens, keys and the BMCs even if their group or others can read or write them
      --key string                    the file of the certificate's key, PEM
      --listen string                 the address of the operator API: IP:PORT, or unix:/path for a socket of mode 0600. Without a certificate IP is of loopback, as the API is in plain text then (default "127.0.0.1:0")
      --no-parent-after duration      with --driven: how long the parent may be silent before the status has no-parent (default 10s)
      --qemu string                   the QEMU of the devices, by its path or a name in PATH (default qemu-system-x86_64)
      --remote stringArray            ENCLOSURE/PORT: a host's port that flightpath ethernet-ports has elsewhere
      --remote-listen string          HOST:PORT: the UDP address for the ports of --remote, as :8433
      --seed uint                     what the frames that a cable loses are picked by. The same number picks the same
      --sockets stringArray           ENCLOSURE/PORT=PATH: the datagram sockets of a host's port, PATH.sw for this end and PATH.vm for the host's
      --tap stringArray               ENCLOSURE/PORT=NAME: the tap of a host's port. It is there and up. Linux only
      --token-file string             the file of the operator API's token, mode 0600, which is made if it is not there (default token in --dir)
      --udp stringArray               ENCLOSURE/PORT=HOST:PORT: an address here for a host's port alone, to which QEMU sends frames as they are
      --uplink string                 SWITCH/PORT=NAME: the tap that a port of a switch leads to, out of the network. Linux only
```

## `flightpath ethernet-ports`

```text
Carry the frames of hosts' ports, which are on taps or sockets of this computer or pod, by UDP to the flightpath
ethernet that has the switches, and back, until SIGINT, SIGTERM or SIGHUP. It needs no rights, and knows nothing of the
cables.

--tap and --sockets are as those of flightpath ethernet, each for one port. The other side names the same ports by --remote.
Either side may start first and come back, also at another address. There is no secrecy and no proof of who sends: the network
between is one that is trusted.

It prints one line of JSON on stdout once it has seen that the taps and sockets are to be had: ports are those that it carries.
A tap or a socket is open while flightpath says that its port has a link, by which a card can see that.

Exit codes:
  0   stopped by a signal
  2   usage error: a bad flag or argument
  5   internal error
  10  a network did not come up, or what serves it ended by itself

Usage:
  flightpath ethernet-ports [flags]

Flags:
  -h, --help[=true|false]     help for ethernet-ports
      --sockets stringArray   ENCLOSURE/PORT=PATH: the datagram sockets of a host's port, PATH.sw for this end and PATH.vm for the host's
      --tap stringArray       ENCLOSURE/PORT=NAME: the tap of a host's port. It is there and up. Linux only
      --to string             HOST:PORT: what --remote-listen is there. A name is looked up again when nothing answers (required)
```

## `flightpath infiniband`

```text
Run the network of a file, one that flightpath make writes or one of yours, and serve an operator API that pulls
cables, switches power, makes faults, and saves and restores all of it, until SIGINT, SIGTERM or SIGHUP. It does what
flightpath serve does, and that runs several networks at once.

ibsim has the fabric, with its links as the cables and the power are, and OpenSM runs at a port of it while the host of that port
has power. Linux only.

In the line on stdout environment is what has a diagnostic program, as iblinkinfo, see the fabric from OpenSM's port. With
--ufm-listen there is ufm too, the address of UFM's API, which is served while the host of OpenSM's port has power. With
--data-port there is guids, the GUID of each of these ports.

Exit codes:
  0   stopped by a signal
  2   usage error: a bad flag, file or address, or a network without what a flag names
  4   refused: the file of a token, a key or the BMCs is open to its group or others
  5   internal error
  10  a network did not come up, or what serves it ended by itself

Usage:
  flightpath infiniband FILE [flags]

Flags:
      --cable-limit stringArray       RATE, as 30MB/s: how much of the cards' data every cable carries at most, in each direction. And ENCLOSURE/PORT=RATE for the cable of one port. It is to compare runs, and flightpath measure-limit finds a rate that this computer holds (default as much as the computer can)
      --cert string                   the file of the certificate of the operator API, PEM, with those that lead to its root
      --client-ca string              the file of the CA that signs the clients' certificates, PEM. Without it a client needs none
      --data-listen string            HOST:PORT: the address, UDP over IPv4, that the cards of --data-port send to
      --data-port stringArray         ENCLOSURE/PORT[=GUID]: an adapter's port that a card of a guest is at, and sends data from. Without its GUID it has one that is made of its name
      --dir string                    the directory of the token and of a directory for each network, of one process at a time (required)
      --driven[=true|false]           a parent sets the facts, by facts/set of the API, and the acts on cables and power are refused
      --fresh[=true|false]            begin anew: all cables in, power everywhere and no partitions. It erases what flightpath wrote in the directories of these networks, and no other file
      --graphql[=true|false]          answer questions in GraphQL about what hangs on what (default true)
  -h, --help[=true|false]             help for infiniband
      --ibsim string                  the program ibsim (required)
      --insecure-files[=true|false]   take the files of tokens, keys and the BMCs even if their group or others can read or write them
      --key string                    the file of the certificate's key, PEM
      --listen string                 the address of the operator API: IP:PORT, or unix:/path for a socket of mode 0600. Without a certificate IP is of loopback, as the API is in plain text then (default "127.0.0.1:0")
      --manager string                the adapter's port that OpenSM is at, enclosure/port (default the first that has a cable)
      --no-parent-after duration      with --driven: how long the parent may be silent before the status has no-parent (default 10s)
      --opensm string                 the program opensm (required)
      --qos[=true|false]              OpenSM's option qos, which some routing engines need against deadlocks
      --routes[=true|false]           write the topology and OpenSM's tables into the directory routes of the network, whenever OpenSM has set them
      --routing-engine string         OpenSM's option routing_engine, with commas between several (default "minhop")
      --saquery string                the program saquery, for the service levels with --routes and --qos
      --token-file string             the file of the operator API's token, mode 0600, which is made if it is not there (default token in --dir)
      --ufm-cert string               the file of the certificate of UFM's API, PEM, with those that lead to its root
      --ufm-key string                the file of the certificate's key, PEM
      --ufm-listen string             the address of UFM's API for partitions, IP:PORT, none for no API. It is of loopback where there is no certificate, as it is in plain text then
      --ufm-token-file string         the file of the token that a client of UFM's API gives
      --ufm-version string            the version of UFM that its API gives as its own (default "6.19.0")
      --umad2sim string               ibsim's library, libumad2sim.so (required)
```

## `flightpath make`

```text
Plan a network with few switches that carries what is asked, and write it with every cable by its ports.
It starts nothing. The ports have the names of the technology, and NAME is before the name of each switch, as compute-leaf-1/p1,
so that networks can run beside each other.

A fat-tree of two tiers has the fewest switches. One of three has as many hosts on a leaf as it takes, and fewer can need fewer
switches: with --rails, try --group.

The file goes to networks/NAME.yaml of a roost, or to stdout without one. It is for people to read and to change, and
flightpath serve runs it. A file that is there is never written over. stderr has what was made, with figures that are worked out
from the cables.

Exit codes:
  0   done
  2   usage error: a bad flag, or no such network
  4   refused: the roost has a network of the name
  5   internal error

Usage:
  flightpath make NAME [flags]

Flags:
      --adapters int        the adapters of a host, where they have no rails (default 1)
      --blocking string     the blocking factor at most, as 2:1 (default 1:1, or a balanced dragonfly)
      --group int           how many hosts share leaves, or as many as a leaf takes if that is less (default what needs the fewest
                            switches in two tiers, and as many as a leaf takes in three)
  -h, --help[=true|false]   help for make
      --hosts int           how many hosts (required)
      --lanes int           the lanes of each cable (default 1 for Ethernet, and 4 for the others)
      --planes int          how many planes, each with switches of its own and a port of every adapter (default 1)
      --radix int           the ports of a switch (default 64)
      --rails int           the adapters of a host, each on a rail of its own
      --rails-on-leaf int   how many rails share a leaf (default 1)
      --roost string        the roost to write to
      --shape string        fat-tree, dragonfly, or dragonfly+ with leaves and spines in its groups (default "fat-tree")
      --technology string   that of a lane, as HDR, NDR, XDR, NVLink or "Ethernet 100" (default "NDR")
```

## `flightpath measure-limit`

```text
Send data over a small InfiniBand fabric in this process, with every cable full in both directions, at limits from
10MB/s to 500MB/s, and print the highest one that flightpath kept to in three runs of a second each, as --cable-limit takes it. It
stops at the first run that does not count, and stderr has why. So it takes from about a second to half a minute, and needs
neither ibsim nor OpenSM. Linux only.

What a computer holds depends on what else it does. So run this while the guests of your lab run and are as busy as they will be,
or it says too much. It says nothing about a real network.

Exit codes:
  0   done
  1   it holds not even the lowest limit
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  flightpath measure-limit [flags]

Flags:
  -h, --help[=true|false]   help for measure-limit
```

## `flightpath nvlink`

```text
Run the network of a file, one that flightpath make writes or one of yours, and serve an operator API that pulls
cables, switches power, makes faults, and saves and restores all of it, until SIGINT, SIGTERM or SIGHUP. It does what
flightpath serve does, and that runs several networks at once.

The domain is served as NMX-C while its primary switch has power. In the line on stdout nmxc is the address of NMX-C. If the
switch has power then, it listens already.

Exit codes:
  0   stopped by a signal
  2   usage error: a bad flag, file or address, or a network without what a flag names
  4   refused: the file of a token, a key or the BMCs is open to its group or others
  5   internal error
  10  a network did not come up, or what serves it ended by itself

Usage:
  flightpath nvlink FILE [flags]

Flags:
      --bmcs string                   the file of the BMCs that tell the GPUs' ids, which nobody else can read. Without it they have none, their health is unknown, and no partition can have them
      --cert string                   the file of the certificate of the operator API, PEM, with those that lead to its root
      --client-ca string              the file of the CA that signs the clients' certificates, PEM. Without it a client needs none
      --dir string                    the directory of the token and of a directory for each network, of one process at a time (required)
      --driven[=true|false]           a parent sets the facts, by facts/set of the API, and the acts on cables and power are refused
      --fresh[=true|false]            begin anew: all cables in, power everywhere and no partitions. It erases what flightpath wrote in the directories of these networks, and no other file
      --graphql[=true|false]          answer questions in GraphQL about what hangs on what (default true)
  -h, --help[=true|false]             help for nvlink
      --insecure-files[=true|false]   take the files of tokens, keys and the BMCs even if their group or others can read or write them
      --key string                    the file of the certificate's key, PEM
      --listen string                 the address of the operator API: IP:PORT, or unix:/path for a socket of mode 0600. Without a certificate IP is of loopback, as the API is in plain text then (default "127.0.0.1:0")
      --multicast-groups uint32       how many multicast groups the partitions may be given in all, 0 for no limit
      --nmxc-cert string              the file of the certificate of NMX-C, PEM, with those that lead to its root
      --nmxc-client-ca string         the file of the CA that signs the clients' certificates, PEM. Without it a client needs none
      --nmxc-key string               the file of the certificate's key, PEM
      --nmxc-listen string            the address of NMX-C, IP:PORT. It is of loopback where there is no certificate, as it is in plain text then (default "127.0.0.1:0")
      --no-parent-after duration      with --driven: how long the parent may be silent before the status has no-parent (default 10s)
      --primary string                the primary switch of the NVLink domain (default the first that has a cable)
      --token-file string             the file of the operator API's token, mode 0600, which is made if it is not there (default token in --dir)
```

## `flightpath report`

```text
Print for the network of a file its radix, blocking factor, worst-case throughput and the rest, whether it is
rail-optimized, and which cables do not fit. It runs nothing.

A file is one that flightpath make writes, and the network has the name of the file. What the file says that the network is
meant to be is an ideal, and the report says how far off the network is, and by which cables or switches. The exit code is 1 if
that is further than the tolerance that the file states, or if it cannot be told. It is 0 whatever the network is like if
somebody has accepted that, by deviationAcceptedBy in the file or by --accepted-by. A file that is broken gives 2.

Exit codes:
  0   the network is as intended, within its tolerance, or somebody has accepted it
  1   it is not, or it cannot be told
  2   usage error: a bad flag, or a file that is not there or is broken
  5   internal error

Usage:
  flightpath report FILE [flags]

Flags:
      --accepted-by string   who has decided what the network is like, or why, in any words: show how far off it is, and exit with 0
  -h, --help[=true|false]    help for report
      --json[=true|false]    print JSON, with every figure exact
```

## `flightpath serve`

```text
Run the network of each file, and serve an operator API that pulls cables, switches power, makes faults, and
saves and restores all of it, until SIGINT, SIGTERM or SIGHUP. The first run has all cables in and power
everywhere, and the next one with the same --dir goes on from what the last one left.

A file is one that flightpath make writes. The network has the name of the file, and its technology says what it is:
"Ethernet 100" and the like are Ethernet, NVLink is NVLink, and all others are InfiniBand. There may be one of each. A
host that is in several files is one host, a port has one cable in all of them, and a switch has a name that no other
file has.

For several networks of a kind give a file of networks by --networks instead, and no options of a kind. It names each
network, with its file and its settings, which have the names of the keys that parliament takes:

  apiVersion: flightpath/v0
  kind: Networks
  networks:
    mgmt: {file: mgmt.yaml}
    storage: {file: storage.yaml, ethernet: {uplink: storage-leaf-1/swp9=tap0, seed: 7}}

The key of an option is its name without what is said of its kind, as ufm.listen for --ufm-listen. Lists are of several, as
sockets and data.ports, and bmcs is under nvlink. A relative path is of the directory of the file.

A site whose file has pods can run in several processes, each with the same files and one --part: the name of a pod, which has
the switches that the file names and their hosts, or spine for what is in no pod. Each Ethernet needs remoteListen, the UDP
address of the spine's process, and spine, by which the pods reach it. Without --part all of it runs here.

  pods: {p1: [leaf-1, leaf-2], p2: [leaf-3, leaf-4]}

All names are those of the files, as host-1/eth0. What is at the hosts' Ethernet ports is said as in flightpath ethernet.
If nothing is said each has a pair of sockets, sockets/HOST-PORT.sw and .vm in the directory of the network. An option of a kind
that none of the files is of is refused.

It prints one line of JSON on stdout once every network is up: api is the URL of the API, tokenFile the file of its
token, and networks has for each where programs find it, as the status of the API has it. A network that fails
later is down until it is started again by the API, and the others go on.

Exit codes:
  0   stopped by a signal
  2   usage error: a bad flag, file or address, or a network without what a flag names
  4   refused: the file of a token, a key or the BMCs is open to its group or others
  5   internal error
  10  a network did not come up, or what serves it ended by itself

Usage:
  flightpath serve {FILE... | --networks FILE} [flags]

Flags:
      --bmcs string                   the file of the BMCs that tell the GPUs' ids, which nobody else can read. Without it they have none, their health is unknown, and no partition can have them
      --cable-limit stringArray       RATE, as 30MB/s: how much of the cards' data every cable carries at most, in each direction. And ENCLOSURE/PORT=RATE for the cable of one port. It is to compare runs, and flightpath measure-limit finds a rate that this computer holds (default as much as the computer can)
      --cert string                   the file of the certificate of the operator API, PEM, with those that lead to its root
      --check[=true|false]            do all that comes before the networks start, print what the devices would be, and start nothing
      --client-ca string              the file of the CA that signs the clients' certificates, PEM. Without it a client needs none
      --data-listen string            HOST:PORT: the address, UDP over IPv4, that the cards of --data-port send to
      --data-port stringArray         ENCLOSURE/PORT[=GUID]: an adapter's port that a card of a guest is at, and sends data from. Without its GUID it has one that is made of its name
      --device stringArray            ENCLOSURE=FILE: an enclosure that QEMU runs, as the file of the device says (default [])
      --dir string                    the directory of the token and of a directory for each network, of one process at a time (required)
      --driven[=true|false]           a parent sets the facts, by facts/set of the API, and the acts on cables and power are refused
      --fresh[=true|false]            begin anew: all cables in, power everywhere and no partitions. It erases what flightpath wrote in the directories of these networks, and no other file
      --graphql[=true|false]          answer questions in GraphQL about what hangs on what (default true)
  -h, --help[=true|false]             help for serve
      --ibsim string                  the program ibsim (required for InfiniBand)
      --insecure-files[=true|false]   take the files of tokens, keys and the BMCs even if their group or others can read or write them
      --key string                    the file of the certificate's key, PEM
      --listen string                 the address of the operator API: IP:PORT, or unix:/path for a socket of mode 0600. Without a certificate IP is of loopback, as the API is in plain text then (default "127.0.0.1:0")
      --manager string                the adapter's port that OpenSM is at, enclosure/port (default the first that has a cable)
      --multicast-groups uint32       how many multicast groups the partitions may be given in all, 0 for no limit
      --networks string               a file that names the networks, with the file and the settings of each, instead of FILE
      --nmxc-cert string              the file of the certificate of NMX-C, PEM, with those that lead to its root
      --nmxc-client-ca string         the file of the CA that signs the clients' certificates, PEM. Without it a client needs none
      --nmxc-key string               the file of the certificate's key, PEM
      --nmxc-listen string            the address of NMX-C, IP:PORT. It is of loopback where there is no certificate, as it is in plain text then (default "127.0.0.1:0")
      --no-parent-after duration      with --driven: how long the parent may be silent before the status has no-parent (default 10s)
      --opensm string                 the program opensm (required for InfiniBand)
      --part string                   run one part of the networks of --networks: a pod by its name there, or spine for what is in no pod
      --primary string                the primary switch of the NVLink domain (default the first that has a cable)
      --qemu string                   the QEMU of the devices, by its path or a name in PATH (default qemu-system-x86_64)
      --qos[=true|false]              OpenSM's option qos, which some routing engines need against deadlocks
      --remote stringArray            ENCLOSURE/PORT: a host's port that flightpath ethernet-ports has elsewhere
      --remote-listen string          HOST:PORT: the UDP address for the ports of --remote, as :8433
      --routes[=true|false]           write the topology and OpenSM's tables into the directory routes of the network, whenever OpenSM has set them
      --routing-engine string         OpenSM's option routing_engine, with commas between several (default "minhop")
      --saquery string                the program saquery, for the service levels with --routes and --qos
      --seed uint                     what the frames that a cable loses are picked by. The same number picks the same
      --sockets stringArray           ENCLOSURE/PORT=PATH: the datagram sockets of a host's port, PATH.sw for this end and PATH.vm for the host's
      --tap stringArray               ENCLOSURE/PORT=NAME: the tap of a host's port. It is there and up. Linux only
      --token-file string             the file of the operator API's token, mode 0600, which is made if it is not there (default token in --dir)
      --udp stringArray               ENCLOSURE/PORT=HOST:PORT: an address here for a host's port alone, to which QEMU sends frames as they are
      --ufm-cert string               the file of the certificate of UFM's API, PEM, with those that lead to its root
      --ufm-key string                the file of the certificate's key, PEM
      --ufm-listen string             the address of UFM's API for partitions, IP:PORT, none for no API. It is of loopback where there is no certificate, as it is in plain text then
      --ufm-token-file string         the file of the token that a client of UFM's API gives
      --ufm-version string            the version of UFM that its API gives as its own (default "6.19.0")
      --umad2sim string               ibsim's library, libumad2sim.so (required for InfiniBand)
      --uplink string                 SWITCH/PORT=NAME: the tap that a port of a switch leads to, out of the network. Linux only
```

## `flightpath version`

```text
Print the version of this build.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  flightpath version [flags]

Flags:
  -h, --help[=true|false]   help for version
```
