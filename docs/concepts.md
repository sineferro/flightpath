# Concepts

What flightpath's words mean, and which of them the site, a program or flightpath itself owns. The
[glossary](reference/glossary.md) has each word in a line or two.

## A site and its cables

A **site** is what the networks run over. It has **enclosures**, which are devices with power, such as a server or a switch, and
**cables** between their ports. A port is named `enclosure/port`, as `leaf-1/p3`. A cable is **up** while it is plugged in and
both of its ends have power. That is all that flightpath knows of a machine: what is inside belongs to
[tyto](https://github.com/sineferro/tyto), which simulates it.

A **path** is what one act of the operator API pulls and puts back. Every cable is a path of its own here, by the name of its end
`a`. In parliament a path is several links that are pulled together, as the cables of one tray.

The cables have one owner. The program `flightpath` holds them itself, as the file of a network has them, and has an API that
changes them. Inside another program they are that program's, and flightpath reads them. One such program is
[parliament](https://github.com/sineferro/parliament), which runs whole sites of machines.

## Networks

A **network** is what runs over some of the cables: Ethernet, InfiniBand or NVLink. Which cables are its own follows from the
names of the ports. Flightpath owns only what nobody else holds, which are the **partitions** of InfiniBand and NVLink. Everything
else is read or worked out anew: the routes of InfiniBand are OpenSM's, and the ids of GPUs come from the BMCs.

A network is `down`, `starting`, `up` or `failed`, and it fails alone. What somebody breaks on purpose is a **fault**, such as a
subnet manager that hangs. [The guide for programs](guides/embed.md#faults) lists the kinds.

## Two halves

Flightpath does two things that share only the cables:

1. **It runs networks.** Frames and packets go from host to host, and the tools that manage such networks get their answers. That
   shows whether software *works* when a cable is out. It says nothing about speed: a cable here is as fast as the computer,
   unless InfiniBand's cables get [a limit](guides/infiniband.md#limit-the-cables), and then it gives ratios of two runs.
2. **It works out what a network is worth.** This half starts nothing. It takes the cables, and for some figures the routes, and
   calculates what the network can carry. That is mathematics about a model, and [its pages](math/figures.md) have the model, each
   proof, and what is taken from whom.

Neither half has been compared with real hardware. [Stand-ins](stand-ins.md) lists what the first half assumes.
[Predictions](math/predictions.md) lists what the second half claims about real networks, and which measurement would show that it
is wrong.

## An ideal and a deviation

The file of a network can say what the network is meant to be: its shape, its blocking factor, its worst-case throughput, its
rails. These are **ideals**. A real room has pillars and short cables, so a good network may be off them. Flightpath says how far
off it is, and somebody may accept that. [What a network is worth](guides/fabric-report.md#ideals-and-tolerances) has the rules.

## Time

A site has a clock, which may run faster than real time or stand. The seconds of an Ethernet switch go by it. What waits for
programs outside, such as OpenSM or a guest, goes by the time of the computer. [The guide for programs](guides/embed.md#time) says
which is which.
