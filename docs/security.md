# Security

What flightpath protects, against what, and where the lines are. [SECURITY.md](../SECURITY.md) says how to report a vulnerability.

## Assets

| Asset | Where it is | Why it matters |
|---|---|---|
| The token of the operator API | `token` in `--dir`, made at the first start | Whoever has it can break the simulated networks, and can have flightpath write a new file wherever its user can (`snapshot`), and open any file that its user can (`restore`), of which the answer tells whether it is there and is a snapshot |
| The logins of BMCs | The file of `--bmcs` | They control machines. Flightpath reads the ids of GPUs with them |
| Keys of certificates | The files of the options for TLS | Who has one can pose as the API |

The file of a token, of `--bmcs` or of a key has to be readable for its owner alone or, where root owns it, for its group too, as
Kubernetes gives a Secret. Flightpath refuses it with exit code 4 otherwise: `chmod 600`. It does not check who the owner is.
`--insecure-files` takes such files all the same, where the mode of a file is not yours to set. A program that
[embeds a network](guides/embed.md) by its `Settings` has this check for the token of UFM's API and the keys of UFM's API and
NMX-C, and turns it off by `InsecureFiles` there. The file of the BMCs is its own to check.

The files of the operator API, and the certificates of NMX-C and UFM's API with their keys and CA, are read again while it
runs, so whoever can write them decides who has the API from then on. A renewed key that others can read is refused too, and the
last good one stays.

## Threat model

- **A BMC malfunctions; it is not an adversary.** It may hang, or answer without end or with nonsense. Every read
  has a limit of time and size, no request of a client waits for a BMC, and [bounds](bounds.md) lists the limits.
- **A guest is trusted.** A program with a card on a simulated fabric can set ports, as it could on a real fabric without keys.
- **The networks are for a lab.** They are no isolation between tenants, although partitions and P_Keys look like it.
- **The operator is trusted**, and so is whoever else has the same user on that computer.
- **Other users of that computer are kept from the operator API and UFM's API by the token, and from little else.** They reach
  every port of loopback, NMX-C's too, and [the sockets of ibsim](#boundaries). Run flightpath on a computer, or in a container,
  whose users you trust.
- **A page in a browser** cannot use the operator API, as each call needs the token in a header that a browser does not send by
  itself. UFM's API is used by programs, so do not log in to it with a browser.
- **ibsim and OpenSM are programs of others**, and run as the user who starts flightpath.

## Boundaries

- **An API is on loopback, or it has TLS.** Without a certificate flightpath refuses any other address. This holds for its own
  API, for NMX-C and for UFM's API. The first two can have a CA for clients too (`--client-ca`, `--nmxc-client-ca`). Each client
  then needs a certificate that this CA signed. Which one it is does not matter. UFM's API has the token alone.
- **A device is a program that you run.** [Its file](guides/devices.md#security) can hand QEMU any argument, and QEMU runs as
  you. Its forwards are on loopback, which every user of the computer reaches, with the logins of the guest alone in the way; its
  console is a socket for your user alone. The management card has no way out of QEMU.
- **NMX-C has no login.** Without `--nmxc-client-ca` whoever reaches its port can make and delete the partitions, as many as they
  like: every user of the computer if it is on loopback, and everybody on the network if it is not. So give it that CA wherever it
  is not on loopback.
- **ibsim's sockets have no login.** They are abstract Unix sockets of Linux, which have no permissions, so the closed directory
  of `--dir` does not cover them. Whoever is on the computer, in the same network namespace, can speak to ibsim as OpenSM and the
  cards do, and change or end the simulated fabric. A container with a network of its own keeps others out.
- **Ports for frames and packets have no login.** `--udp`, `--remote-listen` and `--data-listen` take frames from
  whoever reaches them. Keep them on a network of the lab. The parts of [a split Ethernet](guides/split.md#who-can-join) come to
  `remoteListen` too, and whoever claims to be a pod there has all frames of its trunks.
- **A port can be taken by another program while it is closed.** NMX-C and UFM's API close theirs while their machine has no
  power, and all do between two runs. Another user of the computer may then listen there, and a client that does not check a
  certificate gives them its token. `--listen unix:PATH`, in a directory that only you can write, avoids this for the operator
  API.
- **The login of a BMC goes to the address that the file of `--bmcs` has, and nowhere else**, also if an answer names another.
  Flightpath does not check the certificate there, as most BMCs sign their own. So if the address is wrong, or belongs to another
  machine by now, that machine gets the login. A login is in no error and in no log.
- **Ethernet needs no rights while it runs.** Whoever makes the taps needs `CAP_NET_ADMIN` for a moment, and flightpath does not.

## Real data

Nothing of a real site belongs in this repository, its issues or its tests: names, addresses, serials, GUIDs, cable lists. A
network's file can hold such names. Make one with `flightpath make` to show a problem.
