# Design decisions

Why flightpath is built the way it is. Each entry states a choice that a reader might question, and the reason for it.
[Concepts](concepts.md) and [architecture](architecture.md) come first.

## Networks beside machines

**The networks are a project of their own.** Whoever simulates one machine needs no network, and whoever designs a network needs
no machine. So this module runs by itself, and inside other programs.

**InfiniBand runs the real subnet manager.** What a fabric does when a cable fails is for the most part what its subnet manager
does. OpenSM is open, so flightpath runs it unchanged on a simulated fabric rather than imitating it. ibsim simulates the fabric.
It lacks some things, so there are [patches](../third-party/ibsim), and flightpath also runs with an ibsim that has none.

**NMX-C and UFM are only the calls that a client was seen to need.** Their software is not open, and a guess would look like
knowledge. What flightpath assumes about them is in [stand-ins](stand-ins.md).

**All Ethernet switches are one process.** A cable that is cut then takes effect for all of them at one instant, and nothing has
to converge. The price is that no routing protocol runs, which [stand-ins](stand-ins.md#ethernet) says.

**A host's port is closed while it has no link.** What a card has of its cable is a tap or a socket, and neither has a word for
"no link". But a tap that nobody holds has no carrier, and a socket that is gone cannot be reached. So a card sees it with nothing
between it and flightpath that would have to be told, also when flightpath itself is killed. At the start flightpath opens such a
port for an instant, since a tap that is missing should be found then and not when the cable is put in. A port on UDP stays open:
its card could not tell, and the address that flightpath has learned would be lost.

**A simulated network has a speed only where somebody asks for one.** Without that a cable is as fast as the computer, and a
number measured on it says nothing. A limit is an optional level of fidelity, for comparing two runs of one job on one network,
such as with a cable and without it. It holds only below what the computer that runs flightpath can carry, so flightpath tells
when it could not keep to a limit, and that run does not count. What it gives are ratios. A rate would be taken for a forecast,
and forecasts are the subject of the figures, which say what they leave out.

**Flightpath is under Apache-2.0** for its grant of patents, and because NVIDIA's definition of NMX-C is under it and is in this
repository. tyto, roost and parliament are under BSD-3-Clause alone, so code that needs such a source belongs here.

**The ids of GPUs are read from the BMCs by Redfish**, as nothing else that flightpath knows has them. A BMC is a view and may be
wrong or stale: a node whose Redfish is broken on purpose has wrong ids, or none, in NMX-C too.

**NVIDIA's mock of UFM was no way around a fabric.** It numbers LIDs itself, with nothing behind them.

## Figures

**Capacities, not forecasts.** What a network reaches in use depends on traffic, congestion control, packet sizes and software. A
capacity depends on the cables, can be proved, and holds as a limit for every routing by [the ways that it is
for](math/topology.md#the-model), whatever the rest does. [Predictions](math/predictions.md) says how a measurement can refute
one.

**Two bounds rather than one estimate.** Some figures are NP-hard, or no exact method is known to us. Then the report has a
lower and an upper bound, each with its reason, and calls the figure exact only where both meet.

**Fractions rather than floating point.** Whether a network is at 1:1 is a yes or a no. Rounding would make it a matter of a
tolerance that nobody chose.

**The worst case comes before bisection.** Bisection bandwidth looks at one kind of cut, and two networks with the same can differ
in what they carry ([Jyothi16](math/sources.md)). The report has both, in both of the definitions that people use, since they
differ too.

**A deviation is no error.** Real networks are off their plan. A check that fails for each of them would be switched off, so there
are tolerances, and somebody can accept what is left by name.

**A throughput passes on its proved bound alone.** The file can want a worst-case throughput, as a blocking factor says nothing of
the tiers above the leaves. Between the two bounds the answer is that it cannot be told, and the check fails: a pass on the upper
one would promise what nobody has proved.

## The program

**The API has the words of tyto's, and those of parliament's for cables and power.** So whoever has driven one can drive the
next. They share one contract. [The page on it here](reference/contract.md) has what is this program's own, and a test of
parliament's compares the two documents.

**One way to run a network.** `flightpath ethernet`, `infiniband` and `nvlink` are `flightpath serve` with one file and the
options of one kind. So what holds of one holds of all, and a network that is run alone can join others without a change.

**One network fails alone.** A library that ends the program that uses it is of no use there. So each goroutine is started by one
package that catches a panic, and a test finds a `go` statement anywhere else.

**The packages for programs may change with any release until v1.** Parliament is their one user so far, and what they need will
show with others.
