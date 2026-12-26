# Sources

What the figures rest on. The pages cite an entry with the section that was read, as "[Kim08](sources.md#kim08), 3.1", and
[the index](figures.md) has every figure with its source.

- **Read** names the parts that we opened, not the whole work. A claim that is cited was looked up there.
- **Not read** means that we know the work by its record or by what others say of it, and then the entry says who. We rest no
  proof on such a work.
- **Taken** is what we use of it. "Credit" is where a work had an idea first or has more than we do, and nothing here depends on
  it.

We link papers and keep no copies. If you find a source that has something before the one we name, please [tell
us](../../CONTRIBUTING.md).

## Capacity, cuts and trees

### FordFulkerson56

L. R. Ford, D. R. Fulkerson. *Maximal flow through a network*. Canadian Journal of Mathematics 8, 1956, 399-404.
[doi:10.4153/CJM-1956-045-5](https://doi.org/10.4153/CJM-1956-045-5)

- Read: section 1.
- Taken: the maximum flow is the least cut, also with many senders and receivers.

### Dinitz06

Y. Dinitz. *Dinitz' algorithm: the original version and Even's version*. Theoretical Computer Science, Essays in Memory of Shimon
Even, LNCS 3895, 2006, 218-240. [doi:10.1007/11685654_10](https://doi.org/10.1007/11685654_10), [open
copy](https://www.cs.bgu.ac.il/~dinitz/Papers/Dinitz_alg.pdf)

- Read: introduction. The paper of 1970 (E. A. Dinic, Soviet Mathematics Doklady 11, 1277-1280) was not read.
- Taken: the method by which the maximum flow is found. It changes the time and not the result.

### Duffield99

N. G. Duffield, P. Goyal, A. Greenberg, P. Mishra, K. K. Ramakrishnan, J. E. van der Merwe. *A flexible model for resource
management in virtual private networks*. SIGCOMM 1999, 95-108. [doi:10.1145/316188.316209](https://doi.org/10.1145/316188.316209)

- Read: introduction.
- Taken: the hose model, by that name.

### Fingerhut97

J. A. Fingerhut, S. Suri, J. S. Turner. *Designing least-cost nonblocking broadband networks*. Journal of Algorithms 24(2), 1997,
287-309. [doi:10.1006/jagm.1997.0866](https://doi.org/10.1006/jagm.1997.0866)

- Not read: we found no open copy. That it has the hose model before the name is as Olver tells it (*A note on hierarchical
  hubbing for a generalization of the VPN problem*, Operations Research Letters 44(2), 2016, 191-195).
- Taken: credit only.

### Jyothi16

S. Abdu Jyothi, A. Singla, P. B. Godfrey, A. Kolla. *Measuring and understanding throughput of network topologies*. SC16, 761-772.
[doi:10.1109/SC.2016.64](https://doi.org/10.1109/SC.2016.64), [open copy](https://arxiv.org/abs/1402.2531)

- Read: section II and theorem 2, in version 4 at arXiv.
- Taken: the definition of worst-case throughput; that a bisection is a poor stand-in for it.

### Namyar21

P. Namyar, S. Supittayapornpong, M. Zhang, M. Yu, R. Govindan. *A throughput-centric view of the performance of datacenter
topologies*. SIGCOMM 2021, 349-369. [doi:10.1145/3452296.3472913](https://doi.org/10.1145/3452296.3472913)

- Read: sections 1 and 2, and 3.1 on Clos networks.
- Taken: credit: the nearest work on bounds of the same figure. Its bound from above counts all capacity over the length of the
  ways (theorem 2.2), for networks with as many servers at each switch.

### TowlesDally02

B. Towles, W. J. Dally. *Worst-case traffic for oblivious routing functions*. SPAA 2002, 1-8.
[doi:10.1145/564870.564872](https://doi.org/10.1145/564870.564872)

- Read: how the worst traffic of an oblivious routing is found, by a matching of the largest weight.
- Taken: the worst traffic for a fixed routing is a matching.

### Towles03

B. Towles, W. J. Dally, S. Boyd. *Throughput-centric routing algorithm design*. SPAA 2003, 200-209.
[doi:10.1145/777412.777444](https://doi.org/10.1145/777412.777444)

- Read: section 3.2.
- Taken: the dual of that problem, from which we take two solutions.

### Mollah18

M. A. Mollah, X. Yuan, S. Pakin, M. Lang. *Rapid calculation of max-min fair rates for multi-commodity flows in fat-tree
networks*. IEEE Transactions on Parallel and Distributed Systems 29(1), 2018, 156-168.
[doi:10.1109/TPDS.2017.2746078](https://doi.org/10.1109/TPDS.2017.2746078), [open
copy](https://www.osti.gov/servlets/purl/1416297)

- Read: 2.1, and 3.1 with lemmas 1 and 2, in the accepted manuscript.
- Taken: the definition of a PGFT; the exact throughput of a whole one, which is theirs.

### Yuan09

X. Yuan, W. Nienaber, Z. Duan, R. Melhem. *Oblivious routing in fat-tree based system area networks with uncertain traffic
demands*. IEEE/ACM Transactions on Networking 17(5), 2009, 1439-1452.
[doi:10.1109/TNET.2009.2012853](https://doi.org/10.1109/TNET.2009.2012853)

- Read: II-B and III, with theorem 1.
- Taken: credit: on the full tree the even spread is the best routing for every traffic.

### Kumar01

A. Kumar, R. Rastogi, A. Silberschatz, B. Yener. *Algorithms for provisioning virtual private networks in the hose model*. SIGCOMM
2001, 135-146. [doi:10.1145/383059.383070](https://doi.org/10.1145/383059.383070)

- Read: page 137.
- Taken: credit: what a cable of a tree has to carry under the hose model.

### Shepherd06

F. B. Shepherd, P. J. Winzer. *Selective randomized load balancing and mesh networks with changing demands*. Journal of Optical
Networking 5(5), 2006, 320-339. [doi:10.1364/JON.5.000320](https://doi.org/10.1364/JON.5.000320), [the
application](https://patents.google.com/patent/US20060215666A1/en)

- Not read: we read the authors' patent application US 2006/0215666 A1 instead, paragraphs 31 to 39.
- Taken: credit: traffic split in fixed parts over several trees, and what each of the two phases by a random switch sends.

### Frechette15

A. Frechette, F. B. Shepherd, M. K. Thottan, P. J. Winzer. *Shortest path versus multihub routing in networks with uncertain
demand*. IEEE/ACM Transactions on Networking 23(6), 2015, 1931-1943.
[doi:10.1109/TNET.2014.2353576](https://doi.org/10.1109/TNET.2014.2353576), [open copy](https://arxiv.org/abs/1302.7028)

- Read: II-D and III-B, at arXiv.
- Taken: credit: trees with one hub for each nested region.

### Kodialam06

M. Kodialam, T. V. Lakshman, S. Sengupta. *Maximum throughput routing of traffic in the hose model*. INFOCOM 2006.
[doi:10.1109/INFOCOM.2006.91](https://doi.org/10.1109/INFOCOM.2006.91)

- Not read: we read the patent of the same authors with nearly the same title instead, [US 7,558,209
  B2](https://patents.google.com/patent/US7558209B2/en). We do not know how far the two agree.
- Taken: credit, from the patent: the worst case over the hose model as the figure of a network, for any network and any rates;
  routing in two phases by a random switch, and that it keeps at least half of what ideal routing does where each switch sends as
  much as it takes. We found no bound by trees of the network in it.

### Ni14

W. Ni, C. Huang, J. Wu. *Provisioning high-availability datacenter networks for full bandwidth communication*. Computer Networks
68, 2014, 71-94. [doi:10.1016/j.comnet.2013.12.006](https://doi.org/10.1016/j.comnet.2013.12.006)

- Read: the introduction, and the results on fat-trees.
- Taken: credit: the capacity that each cable of a fat-tree needs so that all traffic of the hose model is carried whichever k
  cables fail.

### Merchant25

S. Merchant, T. J. Edsall, N. Yadav. *IP-based forwarding of bridged and routed IP packets and unicast ARP*. Patent US
12,244,496 B2, Cisco Technology, 2025. [the patent](https://patents.google.com/patent/US12244496B2/en)

- Read: the background.
- Taken: the bisection of a network by its end devices: the least over all divisions of N of them into two groups of N/2.

### Racke02

H. Racke. *Minimizing congestion in general networks*. FOCS 2002, 43-52.
[doi:10.1109/SFCS.2002.1181881](https://doi.org/10.1109/SFCS.2002.1181881)

- Read: the introduction.
- Taken: credit: routing that is fixed by a tree which stands for the cuts of the network.

### Racke08

H. Racke. *Optimal hierarchical decompositions for congestion minimization in networks*. STOC 2008, 255-264.
[doi:10.1145/1374376.1374415](https://doi.org/10.1145/1374376.1374415), [open
copy](https://www.cs.cornell.edu/~abrahao/tdg/papers/p255.pdf), [another](https://www.irif.fr/_media/users/vladu/racke.pdf)

- Read: abstract and introduction.
- Taken: credit: the same over several trees at once.

### Leiserson85

C. E. Leiserson. *Fat-trees: universal networks for hardware-efficient supercomputing*. IEEE Transactions on Computers C-34(10),
1985, 892-901. [doi:10.1109/TC.1985.6312192](https://doi.org/10.1109/TC.1985.6312192)

- Read: section II.
- Taken: the idea and the name.

### Ohring95

S. R. Ohring, M. Ibel, S. K. Das, M. J. Kumar. *On generalized fat trees*. IPPS 1995, 37-44.
[doi:10.1109/IPPS.1995.395911](https://doi.org/10.1109/IPPS.1995.395911)

- Not read: we found no open copy. Mollah18 gives its definition.
- Taken: the XGFT, from which the PGFT comes.

### Zahavi12

E. Zahavi. *Fat-tree routing and node ordering providing contention free traffic for MPI global collectives*. Journal of Parallel
and Distributed Computing 72(11), 2012, 1423-1432. [doi:10.1016/j.jpdc.2012.01.018](https://doi.org/10.1016/j.jpdc.2012.01.018)

- Not read: we found no open copy, nor one of the report of 2010 in which PGFTs are defined. That they are Zahavi's is as
  Gliksberg and others tell it ([arXiv 2211.11818](https://arxiv.org/abs/2211.11818)).
- Taken: credit for the name.

### AlFares08

M. Al-Fares, A. Loukissas, A. Vahdat. *A scalable, commodity data center network architecture*. SIGCOMM 2008, 63-74.
[doi:10.1145/1402958.1402967](https://doi.org/10.1145/1402958.1402967)

- Read: 2.1.2.
- Taken: the word oversubscription for a whole network.

### Schroeder91

M. D. Schroeder, A. D. Birrell, M. Burrows, H. Murray, R. M. Needham, T. L. Rodeheffer, E. H. Satterthwaite, C. P. Thacker.
*Autonet: a high-speed, self-configuring local area network using point-to-point links*. IEEE Journal on Selected Areas in
Communications 9(8), 1991, 1318-1335. [doi:10.1109/49.105178](https://doi.org/10.1109/49.105178), [the
report](https://bitsavers.org/pdf/dec/tech_reports/SRC-RR-59.pdf)

- Read: 4.2 and 6.6.4 of the report of 1990 with the same title, DEC SRC 59, and not the journal.
- Taken: ways that go up and then down.

### Garey76

M. R. Garey, D. S. Johnson, L. Stockmeyer. *Some simplified NP-complete graph problems*. Theoretical Computer Science 1(3), 1976,
237-267. [doi:10.1016/0304-3975(76)90059-1](https://doi.org/10.1016/0304-3975(76)90059-1)

- Read: the parts on the largest cut, and on the cut into two parts of one size, which it proves NP-complete to decide.
- Taken: to find the least cut of a graph into halves is NP-hard, which follows from that.

### Edmonds70

J. Edmonds. *Submodular functions, matroids, and certain polyhedra*. 1970; printed again in LNCS 2570, 2003, 11-26.
[doi:10.1007/3-540-36478-1_2](https://doi.org/10.1007/3-540-36478-1_2)

- Not read: we found no open copy. That it is the origin is as Schrijver03 tells it.
- Taken: credit for polymatroids. The page has a proof of its own.

### Schrijver03

A. Schrijver. *Combinatorial Optimization: Polyhedra and Efficiency*. Springer, 2003. ISBN 978-3-540-44389-6. [The publisher's
page](https://link.springer.com/book/9783540443896)

- Read: chapter 44, (44.56) and theorem 44.5.
- Taken: that all fillings which cannot be raised have one sum is what makes a polymatroid.

### Dally04

W. J. Dally, B. Towles. *Principles and Practices of Interconnection Networks*. Morgan Kaufmann, 2004. ISBN 0-12-200751-4. [The
publisher's page](https://shop.elsevier.com/books/principles-and-practices-of-interconnection-networks/dally/978-0-12-200751-4)

- Read: 3.1.3, 3.3, 9.1 with 9.1.1, 14.3.1, 15.4 and 15.5.1.
- Taken: the bisection of 3.1.3; tree saturation; when adaptive routing cannot deadlock.

## Rails and plans

### Solnushkin13

K. S. Solnushkin. *Automated design of two-layer fat-tree networks*. 2013. [arXiv 1301.6179](https://arxiv.org/abs/1301.6179)

- Read: section 3, with algorithm 1.
- Taken: the sums of a plan of two tiers; the blocking factor of a leaf.

### Wang24

W. Wang, M. Ghobadi, K. Shakeri, Y. Zhang, N. Hasani. *Rail-only: a low-cost high-performance network for training LLMs with
trillion parameters*. HOTI 2024, 1-10. [doi:10.1109/HOTI63208.2024.00013](https://doi.org/10.1109/HOTI63208.2024.00013), [open
copy](https://arxiv.org/abs/2307.12169)

- Read: the introduction and the section on rail-optimized networks, in version 5 at arXiv.
- Taken: the word rail.

### NVIDIA-NCCL

K. Mandakolathur and others. *Doubling all2all performance with NVIDIA Collective Communication Library 2.12*. NVIDIA technical
blog,
2022.
[developer.nvidia.com](https://developer.nvidia.com/blog/doubling-all2all-performance-with-nvidia-collective-communication-library-2-12/)

- Read: the text around figure 1.
- Taken: what is often called rail-optimized.

### Stockmeyer73

L. Stockmeyer. *Planar 3-colorability is polynomial complete*. ACM SIGACT News 5(3), 1973, 19-25.
[doi:10.1145/1008293.1008294](https://doi.org/10.1145/1008293.1008294)

- Read: the first page.
- Taken: to colour a graph with three colours is NP-hard, also one that can be drawn without crossings.

### CLRS01

T. H. Cormen, C. E. Leiserson, R. L. Rivest, C. Stein. *Introduction to Algorithms*, second edition. MIT Press, 2001. ISBN
0-262-03293-7. [The publisher's page](https://mitpress.mit.edu/9780262032933/introduction-to-algorithms/)

- Read: problem 34-3.
- Taken: to colour a graph with three colours is NP-hard.

### NVIDIA-H100

NVIDIA. *DGX SuperPOD: reference architecture featuring NVIDIA DGX H100 systems*, network fabrics.
[docs.nvidia.com](https://docs.nvidia.com/dgx-superpod/reference-architecture-scalable-infrastructure-h100/latest/network-fabrics.html)

- Read: the compute fabric and table 4, as updated on 2025-11-19, and the same part of [the
  document](https://docs.nvidia.com/dgx-superpod-reference-architecture-dgx-h100.pdf), RA-11333-001. Only the latter has the word
  rail-optimized.
- Taken: the words rail-aligned and rail-optimized; the numbers of switches. The table has a node less than 32 a unit, so 31, 63,
  95 and 127, as the fabric manager takes its place. We plan for all 32.

### NVIDIA-B300

NVIDIA. *DGX SuperPOD: reference architecture featuring DGX B300 with XDR*.
[docs.nvidia.com](https://docs.nvidia.com/dgx-superpod/reference-architecture/scalable-infrastructure-b300-xdr/latest/dgx-superpod-architecture.html)

- Read: table 3, on 2026-12-25.
- Taken: the numbers of switches.

### NVIDIA-GB200

NVIDIA. *DGX SuperPOD: reference architecture featuring DGX GB200*, network fabrics.
[docs.nvidia.com](https://docs.nvidia.com/dgx-superpod/reference-architecture-scalable-infrastructure-gb200/latest/network-fabrics.html)

- Read: table 3, as updated on 2025-11-19.
- Taken: the numbers of switches in three tiers.

### NVIDIA-VR

NVIDIA. *NVIDIA DGX SuperPOD: next generation scalable infrastructure for AI factories, reference architecture featuring NVIDIA
DGX Vera Rubin NVL72 systems*.
[docs.nvidia.com](https://docs.nvidia.com/dgx-superpod-reference-architecture-with-dgx-vera-rubin-nvl72.pdf)

- Read: table 3.
- Taken: the numbers of switches in two planes.

### NVIDIA-HGX

NVIDIA. *HGX AI Factory reference architecture*, network logical architecture.
[docs.nvidia.com](https://docs.nvidia.com/reference-architectures/hgx-ai-factory/network-logical-architecture.html)

- Read: table 6, on 2026-12-25.
- Taken: the numbers of switches, and the trunks from a leaf to a spine.

## Dragonflies

### Kim08

J. Kim, W. J. Dally, S. Scott, D. Abts. *Technology-driven, highly-scalable dragonfly topology*. ISCA 2008, 77-88.
[doi:10.1109/ISCA.2008.19](https://doi.org/10.1109/ISCA.2008.19)

- Read: sections 3 and 4, with figures 4 to 6 and note 7.
- Taken: the shape, its symbols and its sizes.

### Shpiner17

A. Shpiner, Z. Haramaty, S. Eliad, V. Zdornov, B. Gafni, E. Zahavi. *Dragonfly+: low cost topology for scaling datacenters*.
HiPINEB 2017, 1-8. [doi:10.1109/HiPINEB.2017.11](https://doi.org/10.1109/HiPINEB.2017.11)

- Read: section II.
- Taken: the shape of Dragonfly+, its name, and when it is balanced. Ulmeanu26 names two mistakes in its proof of 2:1 (III.6 and
  III.7), which cancel out. We take no figure from it.

### Ulmeanu26

V.-A. Ulmeanu, C. Raiciu, I.-I. Dracea. *Understanding the oversubscription behaviour of DragonFly+ networks*. 2026. [arXiv
2609.15955](https://arxiv.org/abs/2609.15955)

- Read: abstract, introduction, section III and the table of topologies, in version 1.
- Taken: sizes to compare with; the shape of Dragonfly+.

### Kodialam04

M. Kodialam, T. V. Lakshman, S. Sengupta. *Efficient and robust routing of highly variable traffic*. HotNets-III, 2004. [open
copy](https://conferences.sigcomm.org/hotnets/2004/HotNets-III%20Proceedings/kodialam.pdf)

- Read: section 3.
- Taken: the bound from below by a random switch, for any rates.

### Valiant82

L. G. Valiant. *A scheme for fast parallel communication*. SIAM Journal on Computing 11(2), 1982, 350-361.
[doi:10.1137/0211027](https://doi.org/10.1137/0211027)

- Not read: we found no open copy. Dally04, 9.1, tells of it.
- Taken: credit: to send each packet to a random place first.

### Garcia12

M. Garcia, E. Vallejo, R. Beivide, M. Odriozola, C. Camarero, M. Valero, and others. *On-the-fly adaptive routing in high-radix
hierarchical networks*. ICPP 2012, 279-288. [doi:10.1109/ICPP.2012.46](https://doi.org/10.1109/ICPP.2012.46), [archived
copy](https://web.archive.org/web/2020id_/https://personales.unican.es/vallejoe/Publications/icpp2012-Adaptive_routing_Dragonfly.pdf)

- Read: section III.
- Taken: that with a random group on the way one local cable can be the narrow place, and what it leaves.

### Prisacari14

B. Prisacari, G. Rodriguez, M. Garcia, E. Vallejo, R. Beivide, C. Minkenberg. *Performance implications of remote-only load
balancing under adversarial traffic in Dragonflies*. INA-OCMC 2014, 1-4.
[doi:10.1145/2556857.2556860](https://doi.org/10.1145/2556857.2556860)

- Read: the paragraphs on routing by a random switch, there called Valiant Any.
- Taken: credit: a random switch of the group on the way evens out the local cables.

### Hastings15

E. Hastings, D. Rincon-Cruz, M. Spehlmann, S. Meyers, A. Xu, D. P. Bunde, V. J. Leung. *Comparing global link arrangements for
dragonfly networks*. CLUSTER 2015, 361-370. [doi:10.1109/CLUSTER.2015.57](https://doi.org/10.1109/CLUSTER.2015.57)

- Not read: we read the authors' slides of 2016 on the same work.
- Taken: credit: how global cables are laid changes the bisection.

### DeSensi20

D. De Sensi, S. Di Girolamo, K. H. McMahon, D. Roweth, T. Hoefler. *An in-depth analysis of the Slingshot interconnect*. SC20.
[doi:10.1109/SC41405.2020.00039](https://doi.org/10.1109/SC41405.2020.00039), [open copy](https://arxiv.org/abs/2008.08886)

- Read: II.B with footnote 3.
- Taken: sizes to compare with.

### Atchley23

S. Atchley, C. Zimmer, J. Lange, D. Bernholdt, V. Melesse Vergara, T. Beck, and others. *Frontier: exploring exascale*. SC23.
[doi:10.1145/3581784.3607089](https://doi.org/10.1145/3581784.3607089), [open copy](https://www.osti.gov/servlets/purl/2438964)

- Read: the part on the interconnect, and table 1.
- Taken: sizes and rates to compare with.

### Allcock25

W. E. Allcock, B. S. Allen, J. Anchell, V. Anisimov, T. Applencourt, A. Bagusetty, and others. *Aurora: architecting Argonne's
first exascale supercomputer for accelerated scientific discovery*. 2025. [arXiv 2509.08207](https://arxiv.org/abs/2509.08207)

- Read: table 1 and 2.2.2, in version 2.
- Taken: sizes and rates to compare with.

### Turisini23

M. Turisini, G. Amati, M. Cestari. *LEONARDO: a pan-European pre-exascale supercomputer for HPC and AI applications*. 2023. [arXiv
2307.16885](https://arxiv.org/abs/2307.16885)

- Read: 2.2 and table 1.
- Taken: sizes and factors to compare with.

### Ponce19

M. Ponce, R. van Zon, S. Northrup, D. Gruner, J. Chen, F. Ertinaz, and others. *Deploying a top-100 supercomputer for large
parallel workloads: the Niagara supercomputer*. PEARC 2019.
[doi:10.1145/3332186.3332195](https://doi.org/10.1145/3332186.3332195), [open copy](https://arxiv.org/abs/1907.13600)

- Read: the paragraph on the interconnect.
- Taken: a factor to compare with.

### Jain16

N. Jain, A. Bhatele, S. White, T. Gamblin, L. V. Kale. *Evaluating HPC networks via simulation of parallel workloads*. SC16,
154-165. [doi:10.1109/SC.2016.13](https://doi.org/10.1109/SC.2016.13)

- Read: table I and the paragraphs on the dragonfly.
- Taken: sizes to compare with.

## Loads and patterns

### Hoefler08

T. Hoefler, T. Schneider, A. Lumsdaine. *Multistage switches are not crossbars: effects of static routing in high-performance
networks*. IEEE Cluster 2008, 116-125. [doi:10.1109/CLUSTR.2008.4663762](https://doi.org/10.1109/CLUSTR.2008.4663762), [open
copy](https://htor.inf.ethz.ch/publications/img/hoefler-ib-congestion.pdf)

- Read: 2.2.2, 3.1, 3.2, 4 and 5.1.
- Taken: the load of a cable, and what it leaves of the rate; the rounds of a pattern one after the other.

### Hoefler09

T. Hoefler, T. Schneider, A. Lumsdaine. *Optimized routing for large-scale InfiniBand networks*. HOTI 2009, 103-111.
[doi:10.1109/HOTI.2009.9](https://doi.org/10.1109/HOTI.2009.9), [open
copy](https://htor.inf.ethz.ch/publications/img/hoefler-ib-routing.pdf)

- Read: II.A and IV.
- Taken: the effective bisection bandwidth.

### ORCS09

T. Schneider, T. Hoefler, A. Lumsdaine. *ORCS: an oblivious routing congestion simulator*. Indiana University, TR-675, 2009. [the
report](https://htor.inf.ethz.ch/publications/img/orcs-tr.pdf)

- Read: 2.5, and in the program ORCS 1.1 the file statistics.cpp.
- Taken: that the mean is of 1 over the load.

### Shahrokhi90

F. Shahrokhi, D. W. Matula. *The maximum concurrent flow problem*. Journal of the ACM 37(2), 1990, 318-334.
[doi:10.1145/77600.77620](https://doi.org/10.1145/77600.77620)

- Read: abstract and introduction.
- Taken: the definition alone. Its scheme is for any demands, and cables of one capacity.

### Bertsekas92

D. P. Bertsekas, R. G. Gallager. *Data Networks*, second edition. Prentice Hall, 1992. ISBN 0-13-200916-1. [from an author's
page](https://web.mit.edu/dimitrib/www/datanets.html)

- Read: 6.5.2, pages 524 to 528.
- Taken: max-min fair rates, how to find them, and that each flow has a bottleneck.

### Thakur05

R. Thakur, R. Rabenseifner, W. Gropp. *Optimization of collective communication operations in MPICH*. International Journal of
High Performance Computing Applications 19(1), 2005, 49-66.
[doi:10.1177/1094342005051521](https://doi.org/10.1177/1094342005051521)

- Read: 4.3 to 4.5, 5.1 and 5.3, in a manuscript whose sections may have other numbers in print.
- Taken: the rounds of the linear shift and of recursive doubling.

### Patarasuk09

P. Patarasuk, X. Yuan. *Bandwidth optimal all-reduce algorithms for clusters of workstations*. Journal of Parallel and Distributed
Computing 69(2), 2009, 117-124. [doi:10.1016/j.jpdc.2008.09.002](https://doi.org/10.1016/j.jpdc.2008.09.002), [open
copy](https://www.cs.fsu.edu/~xyuan/paper/09jpdc.pdf)

- Read: the section on the algorithm.
- Taken: the rounds of allreduce by ring.

### Moody09

A. Moody. *Contention-free routing for shift-based communication in MPI applications on large-scale InfiniBand clusters*. Lawrence
Livermore National Laboratory, LLNL-TR-418522, 2009. [doi:10.2172/967277](https://doi.org/10.2172/967277)

- Read: 3.4, 3.5, 4.4 and 4.5.
- Taken: a shift is free of contention if the ranks are in the order of the nodes, with the proof for two levels and for three.
  The proofs are for clusters whose highest switches have ports left over. That it holds for full ones is said there without a
  proof.

### Zahavi10

E. Zahavi, G. Johnson, D. J. Kerbyson, M. Lang. *Optimized InfiniBand fat-tree routing for shift all-to-all communication
patterns*. Concurrency and Computation: Practice and Experience 22(2), 2010, 217-231.
[doi:10.1002/cpe.1527](https://doi.org/10.1002/cpe.1527)

- Not read: only the abstract, as we found no open copy. Our claims on shifts rest on Moody09.
- Taken: credit for the routing.

### Steele14

G. L. Steele Jr., D. Lea, C. H. Flood. *Fast splittable pseudorandom number generators*. OOPSLA 2014, 453-472.
[doi:10.1145/2660193.2660195](https://doi.org/10.1145/2660193.2660195), [open
copy](https://gee.cs.oswego.edu/dl/papers/oopsla14.pdf)

- Read: the text on SplitMix, with figures 16 and 17.
- Taken: the step of the generator, and that the constants of the mixing are David Stafford's.

### Vigna15

S. Vigna. *splitmix64.c*, 2015. In the public domain. [the program](https://prng.di.unimi.it/splitmix64.c)

- Read: all of it.
- Taken: the mixing of the generator, number for number.

### Lemire19

D. Lemire. *Fast random integer generation in an interval*. ACM Transactions on Modeling and Computer Simulation 29(1), 2019.
[doi:10.1145/3230636](https://doi.org/10.1145/3230636), [open copy](https://arxiv.org/abs/1805.10941)

- Read: algorithms 1 and 3.
- Taken: how to draw below a number without favour.

### Pfister05

G. Pfister, M. Gusat, W. Denzel, D. Craddock, N. Ni, W. Rooney, and others. *Solving hot spot contention using InfiniBand
architecture congestion control*. HPI-DC 2005. [open
copy](https://cercs.gatech.edu/www.cercs.gatech.edu/hpidc2005/presentations/GregPfister.pdf)

- Read: sections I and II.
- Taken: what a full cable does to flows that do not use it.

## Deadlocks and lanes

### DallySeitz87

W. J. Dally, C. L. Seitz. *Deadlock-free message routing in multiprocessor interconnection networks*. IEEE Transactions on
Computers C-36(5), 1987, 547-553. [doi:10.1109/TC.1987.1676939](https://doi.org/10.1109/TC.1987.1676939)

- Read: section II, with theorem 1.
- Taken: the channel dependency graph, and that without a cycle there is no deadlock.

### Schwiebert01

L. Schwiebert. *Deadlock-free oblivious wormhole routing with cyclic dependencies*. IEEE Transactions on Computers 50(9), 2001,
865-876. [doi:10.1109/12.954503](https://doi.org/10.1109/12.954503)

- Read: not the journal, but the abstract of the paper of the same title at SPAA 1997,
  [doi:10.1145/258492.258507](https://doi.org/10.1145/258492.258507). It has a counterexample to the theorem of DallySeitz87.
- Taken: that a cycle need not deadlock.

### Domke11

J. Domke, T. Hoefler, W. E. Nagel. *Deadlock-free oblivious routing for arbitrary topologies*. IPDPS 2011, 616-627.
[doi:10.1109/IPDPS.2011.65](https://doi.org/10.1109/IPDPS.2011.65), [open
copy](https://htor.inf.ethz.ch/publications/img/domke_deadlock_free_routing.pdf)

- Read: section III, and the beginning of IV.
- Taken: dfsssp; the limits of the theorem.

### Schneider16

T. Schneider, O. Bibartiu, T. Hoefler. *Ensuring deadlock-freedom in low-diameter InfiniBand networks*. HOTI 2016, 1-8.
[doi:10.1109/HOTI.2016.015](https://doi.org/10.1109/HOTI.2016.015), [open
copy](https://htor.inf.ethz.ch/publications/img/ib_deadlock.pdf)

- Read: section II.
- Taken: how a switch picks the lane.

### Skeie02

T. Skeie, O. Lysne, I. Theiss. *Layered shortest path (LASH) routing in irregular system area networks*. IPDPS 2002.
[doi:10.1109/IPDPS.2002.1016559](https://doi.org/10.1109/IPDPS.2002.1016559)

- Read: section 3.
- Taken: lash.

### OpenSM

linux-rdma/opensm, *current-routing.txt*, release 3.3.24. [the
document](https://github.com/linux-rdma/opensm/blob/3.3.24/doc/current-routing.txt)

- Read: the parts on LASH and DOR.
- Taken: that lash gives a pair one level both ways.

## Rates

### Linux

Linux 6.12, *drivers/infiniband/core/verbs.c*, `ib_rate_to_mbps`. [the
file](https://github.com/torvalds/linux/blob/v6.12/drivers/infiniband/core/verbs.c)

- Read: that function.
- Taken: the signalled rates of InfiniBand. The function has the rate of a port and names no technology. From HDR on that of a
  lane follows by division, and the pages on transceivers below carry the claim.

### Mellanox12

Mellanox Technologies. *Mellanox InfiniBand FDR 56Gb/s for server and storage interconnect solutions*, a white paper, June 2011.
[network.nvidia.com](https://network.nvidia.com/pdf/whitepapers/WP_InfiniBand_FDR.PDF)

- Read: the part on encoding.
- Taken: the codes of SDR to FDR, and the signal of FDR.

### Dell

Dell. *Mellanox M4001T and M4001F*, technical specifications.
[dell.com](https://www.dell.com/en-an/work/shop/cty/pdp/spd/mellanox-m4001)

- Read: the product page, on 2026-12-25. It may vanish.
- Taken: FDR10.

### NVIDIA-HDR

NVIDIA. *MMS1W50-HM transceiver*, specifications.
[networking-docs.nvidia.com](https://networking-docs.nvidia.com/mms1w50hmspec/specifications)

- Read: the page, on 2026-12-25.
- Taken: 26.5625 GBd with four levels, so 53.125 Gb/s a lane.

### NVIDIA-NDR

NVIDIA. *MMS4X00-NS400 transceiver*, specifications.
[networking-docs.nvidia.com](https://networking-docs.nvidia.com/mms4x00ns400/specifications)

- Read: the page, on 2026-12-25.
- Taken: 53.125 GBd with four levels.

### NVIDIA-XDR

NVIDIA. *MMS4B10-XM transceiver*, specifications.
[networking-docs.nvidia.com](https://networking-docs.nvidia.com/mms4b10xmtro1600g/specifications)

- Read: the page, on 2026-12-25.
- Taken: 106.25 GBd with four levels.

### IBTA

InfiniBand Trade Association. *New specification updates*, on release 2.0 of volumes 1 and 2.
[infinibandta.org](https://infinibandta.org/infiniband-trade-association-advances-high-performance-networking-with-new-specification-updates-and-record-plugfest-participation/)

- Read: the announcement. The specification itself was not read.
- Taken: 200 Gb/s a lane, and that XDR has a new FEC.

### mstflint

NVIDIA. *mstflint*, the program mlxlink, its files mlxlink_maps.cpp and mlxlink_commander.cpp.
[github.com](https://github.com/Mellanox/mstflint/tree/master/mlxlink/modules)

- Read: the lists of codes, and which the program takes for HDR and NDR, on 2026-12-25.
- Taken: support for the codes of HDR and NDR. It is the list of a program, and not the standard.

### Bliss22

W. Bliss, X. Wang, S. Ramesh, P. Sun, H. Wong. *Proposal of inner code for 200 Gb/s per lambda IM-DD optical PMD*. IEEE P802.3df,
November 2022. [ieee802.org](https://www.ieee802.org/3/df/public/22_11/bliss_3df_01b_%202211.pdf)

- Read: the slide "Inner Code Rate and Prior Ethernet Rates".
- Taken: the chain from data to signal for 25, 100 and 200 Gb/s, factor by factor.

### Gustlin12

S. Bates, M. Brown, R. Cideciyan, M. Gustlin, and others. *Backplane NRZ FEC baseline proposal*. IEEE P802.3bj, March 2012.
[ieee802.org](https://www.ieee802.org/3/bj/public/mar12/gustlin_01_0312.pdf)

- Read: the slides on the code.
- Taken: the FEC of 25 Gb/s, which costs no rate.

### Nicholl19

S. Nicholl, B. Jones. *Baseline proposal for 4-lane interleaved 100G FEC*. IEEE P802.3ck, May 2019.
[ieee802.org](https://www.ieee802.org/3/ck/public/19_05/nicholl_3ck_01b_0519.pdf)

- Read: the slides on rates.
- Taken: 50 and 100 Gb/s a lane.

### Bhatt00

V. Bhatt and others. *Serial LAN PHY proposal*. IEEE 802.3ae, March 2000.
[ieee802.org](https://www.ieee802.org/3/ae/public/mar00/bhatt_1_0300.pdf)

- Read: the slides on the code.
- Taken: 10 Gb/s a lane.
