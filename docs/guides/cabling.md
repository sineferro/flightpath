# Making a network

`flightpath make` turns a few parameters into a network with every cable: which port of which switch or host is joined to which.
It starts nothing. The package `topology/cabling` does the same for programs.

## From parameters to a file

This makes the network of 16 hosts with four adapters, each on a rail of its own:

```
$ flightpath make compute --hosts 16 --rails 4 --radix 16 > compute.yaml
compute: 16 hosts with 4 ports each, 12 switches (8 leaves, 4 spines), 128 cables
blocking factor 1:1; worst-case throughput 1
```

The file goes to stdout, and what you see to stderr. [`flightpath report`](fabric-report.md) reports what a file is worth, and
[`flightpath serve`](alone.md) runs it.

If you have a roost, which is a directory with a `roost.yaml`, `--roost` writes there. This is `networks/mgmt.yaml` of it, and a
file that is there is never written over:

```
$ flightpath make mgmt --roost roost --hosts 16 --radix 48 --technology "Ethernet 25"
mgmt: 16 hosts with 1 ports each, 1 switches (1 leaves), 16 cables
blocking factor none, as no switch is above another; worst-case throughput 1
```

More of them:

```
$ flightpath make storage --hosts 40 --blocking 3:1 --radix 32 --technology HDR > storage.yaml
storage: 40 hosts with 1 ports each, 3 switches (2 leaves, 1 spines), 54 cables
blocking factor 20:7; worst-case throughput 7/20
```
```
$ flightpath make wide --hosts 64 --rails 8 --planes 2 --rails-on-leaf 2 --lanes 2 > wide.yaml
wide: 64 hosts with 16 ports each, 48 switches (32 leaves, 16 spines), 2048 cables
blocking factor 1:1; worst-case throughput 1
```
```
$ flightpath make large --hosts 72 --shape dragonfly --radix 7 > large.yaml
large: 72 hosts with 1 ports each, 36 switches (36 routers), 162 cables
blocking factor 2:3 in a group, 1:1 between groups; worst-case throughput at least 9/17, at most 9/16
```

[The reference](../reference/cli.md) has all options. Where there is no such network the exit code is 2, and the error ends with
what to change.

**What `make` makes, [`flightpath report`](fabric-report.md) finds as it was meant to be**, by the same rules. Tests hold the two
against each other for thousands of parameters. So rails are refused for one host, and where each host would be in a group by
itself, as with `--group 1`: with no two hosts to compare nobody can see that they share leaves.

The figures are not those of the plan: they are worked out from the cables that were made, by the packages that judge any network.
Tests hold both against each other for many parameters.

## What is made

| | |
|---|---|
| `--rails N` | A fat-tree that is [rail-optimized](../math/rails.md), with two tiers by its plan with the fewest switches, and with three where these do not suffice, which is at 1:1 only. In three tiers a group has as many hosts as a leaf takes, unless `--group` says fewer: that can need fewer switches, and is not tried. For 300 hosts with 8 rails on 64 ports it makes 224 switches, and 200 with `--group 30`. Every leaf has as many cables to each spine. Some two hosts have to share leaves |
| `--adapters N` | A fat-tree without rails. If all adapters fit one switch, there is one. Else it has two tiers, with the fewest switches that a tree can have whose leaves are cabled alike, with as many cables to each spine. Where two tiers do not suffice it has three, at 1:1 only, with as many hosts on a leaf as it takes. That is not always the least: for 513 hosts on 32 ports it makes 97 switches, and 90 would do |
| `--shape dragonfly`, `dragonfly+` | A [dragonfly](../math/dragonfly.md#a-plan), balanced unless `--blocking` is there. It can have more places than there are hosts: they are filled in order. It has one plane and no rails, so `--planes` above 1 and `--rails` are refused |

**The names are those of the network as it runs**: `host-1/hca0` is cabled to `compute-leaf-1/p1`. A switch has the network's name
in its own, so that networks can run beside each other, and the hosts are the same in all. The ports have the names [of the
technology](../reference/network-file.md#names).

The ports are used in this order, and the same parameters always give the same file:

- A host has its ports by rail, or by adapter, and those of one by plane.
- Without rails the places are filled with the first adapter of every host, then with the second of every host. So the adapters of
  a host are on leaves of their own if there are at least as many hosts as a leaf has places.
- A leaf has its hosts from its first port on, one rail after the other, then its cables up, all to one spine and then to the
  next.
- A spine has a cable of each leaf, then the second one of each.
- A router has its hosts, then the cables in its group, then those to other groups. The cables between two groups are on routers
  one after the other. Ports that stay over are [empty](../math/dragonfly.md#the-shape), and the report takes that for no fault.

## The file

[The file of a network](../reference/network-file.md) has every key. You may write one by hand, or change one that was made.
`make` writes the shape, the blocking factor and the rails as [what the network is meant to
be](fabric-report.md#ideals-and-tolerances). A `throughput` is for you to add: no more than what `make` has printed.
