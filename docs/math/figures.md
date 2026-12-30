# Every figure, its source and its test

This is the index of the mathematics: for each figure the page with its definition or proof, where it comes from, the function
that has it and the tests that hold it. The works behind the short names are in [Sources](sources.md).

How to read "Whose":

- **Taken**: the definition or result is that of the source.
- **Taken, proof ours**: known, and proved again on our page for the case at hand.
- **Ours**: we made it. We found nobody who has it, which after a short search is not the same as being the first.

Everything is worked out in whole fractions, so no figure has a rounding error but one: the lower bound by trees is rounded down
to a small unit, so it is a bound still.

**What has been checked, and what has not.** The figures are proved from the model, held against going through all cases on small
networks, and compared with sizes that others printed. Loads and deadlocks are worked out from tables that OpenSM made for
simulated switches, and what is known of its engines comes out. **No figure was compared with a measurement on a real network.**
[Predictions](predictions.md) has what such a measurement would have to show.

## What a network can carry

Page: [The figures of a fabric](topology.md), and [What a cable carries](rates.md).

| Figure | Whose | Source | Function | Tests |
|---|---|---|---|---|
| Rate of a lane | Taken; XDR's code is assumed | [the table](rates.md#the-table) | `topology.LaneRate` | `topology.TestLanes` |
| Radix, tiers | As told | | `topology.Fabric.Radix`, `topology.Fabric.Tiers` | `topology.TestRadixAndBlocking`, `topology.TestDragonflyPlus` |
| Hop count | Taken: shortest ways | | `topology.Fabric.Hops` | `topology.TestAgainstBruteForce` |
| Blocking factor of a leaf | Taken | [Solnushkin13](sources.md#solnushkin13), 3 | `topology.Fabric.Blocking` | `topology.TestRadixAndBlocking` |
| Flow | Taken | [FordFulkerson56](sources.md#fordfulkerson56), 1; [Dinitz06](sources.md#dinitz06) | `topology.Fabric.Flow` | `topology.TestAgainstBruteForce`, `topology.TestFlowsInTrees` |
| Worst-case throughput T | Taken, up to 1 | [Jyothi16](sources.md#jyothi16), II-A | `topology.Fabric.Throughput` | those below |
| T from above, by cuts | Taken, proof ours | one line from the least cut | the same | `topology.TestAgainstBruteForce`, `topology.TestHalvesAreCuts`, `topology.TestNoHalfIsNarrower` |
| T from below, theorem 1: trees | Ours, from known parts. For whole trees the exact value is known | [Mollah18](sources.md#mollah18), lemma 2; [Yuan09](sources.md#yuan09), theorem 1; [Kumar01](sources.md#kumar01); [Shepherd06](sources.md#shepherd06); [Frechette15](sources.md#frechette15); [Racke02](sources.md#racke02) | the same | `topology.TestPacked`, `topology.TestTreesAgainstAllTraffic`, `topology.TestRadix64Damaged` |
| T from below, by shortest ways | Taken: two solutions of a known dual | [TowlesDally02](sources.md#towlesdally02); [Towles03](sources.md#towles03), 3.2 | the same | `topology.TestSpreadBeatsTrees` |
| Bisection bandwidth, by terminals | Taken; how an odd number and the switches are treated is ours | [Merchant25](sources.md#merchant25), background | `topology.Fabric.Bisection` | `topology.TestAgainstBruteForce`, `topology.TestHalf` |
| Bisection bandwidth, of all | Taken | [Dally04](sources.md#dally04), 3.1.3 | `topology.Fabric.BisectionOfAll` | `topology.TestAgainstBruteForce` |
| T m <= B <= m | Ours, elementary | | both | `topology.TestAgainstBruteForce`, `topology.TestFlowsInTrees` |
| Bisection of two tiers, theorem 2 | Ours, no source found | | both | `topology.TestCountingAgainstBruteForce`, `topology.TestTwoTiers` |
| Islands | Taken: connected parts | | `topology.Fabric.Islands` | `topology.TestInTwoPieces` |
| Is it a fat-tree? | The shape is taken, the proof ours | [Mollah18](sources.md#mollah18), 2.1 | `topology.Fabric.FatTree` | `topology.TestFatTree` |
| Cables to change in a tree | Ours, no proof of the least | | `topology.Fabric.Repair` | `report.TestTreeRepairs`, `report.TestFaultsOfTheMade` |

## Dragonflies

Page: [Dragonflies](dragonfly.md).

| Figure | Whose | Source | Function | Tests |
|---|---|---|---|---|
| Shape, largest size, balance | Taken | [Kim08](sources.md#kim08), 3.1; [Ulmeanu26](sources.md#ulmeanu26) | `dragonfly.Read`, `dragonfly.Plan` | `dragonfly.TestPublished`, `dragonfly.TestAtLeastAsKimHasIt` |
| The groups are the only ones | Ours | | `dragonfly.Read` | `dragonfly.TestFoundIsTheOnly` on a sample of small ones, `dragonfly.TestRing` |
| Local and global blocking factor | Ours, after that of a leaf | | `dragonfly.Dragonfly.Blocking` | `dragonfly.TestExamples` |
| T from below, by a random switch | Taken; how it is routed is ours | [Kodialam04](sources.md#kodialam04), 3; [Kodialam06](sources.md#kodialam06), the patent; [Jyothi16](sources.md#jyothi16), theorem 2 | `dragonfly.Dragonfly.Throughput` | `dragonfly.TestBoundsFollowTheirRule`, `dragonfly.TestNoFlowIsBelowTheBound` |
| T from above, by global cables | Ours, by a common argument | [Dally04](sources.md#dally04), 9.1.1; [Namyar21](sources.md#namyar21), theorem 2.2 | the same | `dragonfly.TestExactWorstCase`, `dragonfly.TestWorstNeighbour` |
| Formulas of a plan | Ours | | `dragonfly.Design.Figures` | `dragonfly.TestFormulaIsWhatTheCablesSay`, `dragonfly.TestExactFrom` |
| Two groups, and all groups at once | The patterns are taken | [Kim08](sources.md#kim08), 4.2 | `dragonfly.Dragonfly.Pair`, `dragonfly.Dragonfly.Neighbours` | `dragonfly.TestExamples`, `dragonfly.TestAnotherShift` |
| Hop count by minimal ways | Taken, counted in switches | [Kim08](sources.md#kim08), 3.1 | `dragonfly.Dragonfly.Hops` | `dragonfly.TestShorterThanMinimal` |
| The plan with the fewest switches | Ours, by trying all | | `dragonfly.Plan` | `dragonfly.TestPlanIsTheLeast` |
| Cables to change | Ours, no proof of the least | | `dragonfly.Dragonfly.Repair` | `report.TestDragonflyRepairs`, `report.TestFaultsOfTheMade`, `report.TestFaultsOfTheUnlike` |

## Rails

Page: [Rails](rails.md).

| Figure | Whose | Source | Function | Tests |
|---|---|---|---|---|
| Rail | Taken | [Wang24](sources.md#wang24) | | |
| Rail-aligned, rail-optimized, rail-only | The words are taken, the definition is ours | [NVIDIA-H100](sources.md#nvidia-h100) | `rails.Cabled`, `rails.Now` | `rails.TestMeaning`, `rails.TestCases` |
| "Cannot be told" is NP-hard to close | Taken for graphs, the step to rails is ours | [Stockmeyer73](sources.md#stockmeyer73); [CLRS01](sources.md#clrs01), 34-3 | | |
| Cables to move | Ours, with a proof of the least | | `rails.Cabled` | `rails.TestList` |
| Leaves and spines of two tiers | Taken; the least u and the proofs are ours | [Solnushkin13](sources.md#solnushkin13), 3 | `rails.Two` | `rails.TestFewest`, `rails.TestPublished` |
| Three tiers | Ours | | `rails.Three` | `rails.TestFewestOfThree`, `rails.TestThree` |

## Loads and deadlocks

Page: [Loads and deadlocks](routes.md).

| Figure | Whose | Source | Function | Tests |
|---|---|---|---|---|
| Load | Taken | [Hoefler08](sources.md#hoefler08), 3.1 | `routes.Network.Load` | `routes.TestAgainstTheFabric` |
| Equal | Taken, on fixed ways | [Shahrokhi90](sources.md#shahrokhi90) | `routes.Load.Equal` | `routes.TestFairByHand` |
| In step | Taken, but for what it is divided by | [Hoefler08](sources.md#hoefler08), 5.1 | `routes.Network.InStep` | `routes.TestInStep` |
| Kept, Kept by the worst | Ours | | `routes.Load.Kept`, `routes.Network.KeptByWorst` | `routes.TestSlowTerminal`, `routes.TestKeptByWorst` |
| Max-min fair rate, bottleneck | Taken | [Bertsekas92](sources.md#bertsekas92), 6.5.2 | `routes.Network.Fair` | `routes.TestFairIsFair`, `routes.TestFairBySearch` |
| Effective bisection bandwidth | Taken | [Hoefler08](sources.md#hoefler08), 3.2; [Hoefler09](sources.md#hoefler09), IV.A | `routes.Network.EffectiveBisection` | `routes.TestEffectiveBisection`, `routes.TestBisectionBounds` |
| The same at fair rates | Ours | | the same | the same |
| Cycle | Taken | [DallySeitz87](sources.md#dallyseitz87), II; [Schneider16](sources.md#schneider16), II | `routes.Network.Deadlock` | `routes.TestDeadlock`, `routes.TestDeadlockBySearch` |
| Linear shift | Taken | [Thakur05](sources.md#thakur05), 4.3 | `routes.Shift` | `routes.TestPatterns`, `routes.TestShiftOnAFatTree` |
| Ring | Taken | [Patarasuk09](sources.md#patarasuk09) | `routes.Ring` | `routes.TestPatterns` |
| Recursive doubling | Taken | [Thakur05](sources.md#thakur05), 4.4 and 4.5 | `routes.RecursiveDoubling` | `routes.TestPatterns` |
| Random numbers | Taken | [Steele14](sources.md#steele14); [Vigna15](sources.md#vigna15); [Lemire19](sources.md#lemire19) | `routes.Permutation` | `routes.TestSplitMix`, `routes.TestDrawnAgain`, `routes.TestPermutation` |
