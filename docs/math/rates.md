# What a cable carries

Every figure starts from the rate of a cable, so a wrong rate would make all of them wrong. This page has how each comes about.

**A rate here is a data rate in one direction**: what is left of the signal after line coding and forward error correction (FEC).
It still has the headers of packets in it, so a program always sees less. A cable has the rate of a lane times its lanes.
`topology.LaneRate` has the numbers of the table as whole fractions, and `topology.TestLanes` holds it to them.

## The table

| Technology | Signalled, Gb/s a lane | Code | Data, Gb/s a lane | Sources for the signal; for the code |
|---|---|---|---|---|
| SDR | 5/2 | 4/5 | 2 | [Linux](sources.md#linux); [Mellanox12](sources.md#mellanox12) |
| DDR | 5 | 4/5 | 4 | the same |
| QDR | 10 | 4/5 | 8 | the same |
| FDR10 | 165/16 = 10.3125 | 32/33 | 10 | [Dell](sources.md#dell), which has four lanes with 41.25 signalled and 40 left. It does not name the code |
| FDR | 225/16 = 14.0625 | 32/33 | 150/11 = 13.636... | [Mellanox12](sources.md#mellanox12) for both |
| EDR | 825/32 = 25.78125 | 32/33 | 25 | [Linux](sources.md#linux); as Ethernet with 25 Gb/s a lane |
| HDR | 425/8 = 53.125 | 16/17 | 50 | [Linux](sources.md#linux), [NVIDIA-HDR](sources.md#nvidia-hdr); as Ethernet with 50 |
| NDR | 425/4 = 106.25 | 16/17 | 100 | [Linux](sources.md#linux), [NVIDIA-NDR](sources.md#nvidia-ndr); as Ethernet with 100 |
| XDR | 425/2 = 212.5 | not known, 16/17 taken | 200 | [Linux](sources.md#linux), [NVIDIA-XDR](sources.md#nvidia-xdr); see below |
| Ethernet 10 | 165/16 = 10.3125 | 32/33 | 10 | [Bhatt00](sources.md#bhatt00) for both |
| Ethernet 25 | 825/32 = 25.78125 | 32/33 | 25 | [Gustlin12](sources.md#gustlin12), [Bliss22](sources.md#bliss22) |
| Ethernet 50 | 425/8 = 53.125 | 16/17 | 50 | [Nicholl19](sources.md#nicholl19) |
| Ethernet 100 | 425/4 = 106.25 | 16/17 | 100 | [Bliss22](sources.md#bliss22), [Nicholl19](sources.md#nicholl19) |

## The codes

- **4/5** is 8b/10b: ten bits on the wire for eight of data.
- **32/33** is 64b/66b. With the FEC RS(528,514) the same is left. There 256 bits go in blocks of 257, and 514 symbols in blocks
  of 528: 256/257 x 514/528 = 32/33. So a lane of 25 Gb/s carries as much with this FEC as without
  ([Gustlin12](sources.md#gustlin12)).
- **16/17** is the FEC RS(544,514) over the same blocks: 256/257 x 514/544 = 16/17.

[Bliss22](sources.md#bliss22) has the chain for 25, 100 and 200 Gb/s of Ethernet, factor by factor. Markers by which lanes are
aligned are not in these ratios. If they take a part of the data rate, it is a small one, and a limit stays a limit.

## What is not known

- **InfiniBand from EDR on.** The rates of the signal are published. We found no open document of the InfiniBand Trade Association
  that has the codes of EDR, HDR and NDR. We take those of Ethernet at the same signal, and the products are just the rates by
  which the technologies are sold. For HDR and NDR NVIDIA's own program supports it: it takes RS(544,514), or for NDR one of low
  latency, 272 for 257, with as much left ([mstflint](sources.md#mstflint)).
- **XDR.** The Trade Association speaks of 200 Gb/s a lane and of a new FEC ([IBTA](sources.md#ibta)), and does not say which.
  With 16/17 it is exactly 200. A code with less left would make every figure of an XDR network too high by the same factor.
  Ratios, as blocking factors and throughput, would stay as they are.
- **The standards themselves were not read**: neither IEEE 802.3 nor the specification of InfiniBand. For Ethernet the sources are
  contributions to the standard.

## Names that mislead

- **"56 Gb/s FDR"** and "40 Gb/s QDR" are rates on the wire of four lanes. What is left is 600/11 = 54.5 and 32.
- Some tables give four lanes of EDR 97 Gb/s and of FDR10 39. They take 64/66 of the rounded 100 and 40, and not of what is
  signalled.
