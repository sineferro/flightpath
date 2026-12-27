# How a card keeps to a limit

A cable with [a limit](../guides/infiniband.md#limit-the-cables) makes packets wait. This page is how flightpath tells a card to
wait, for whoever writes a card. It has all that a card needs beside [the format of the
datagrams](../../internal/infiniband/wire). Examples of the two commands, with those that a reader has to drop, are in
[datagrams.txt](../../internal/infiniband/wire/testdata/datagrams.txt).

A card without this goes on working. With a limit it loses packets where its cable is full. A card with this also works with a
flightpath that does not know it.

## In short

The card counts the bytes that it has sent. Flightpath says how many it may have sent. The card sends a packet only if its count
stays within that. Both numbers are totals and not differences, so a datagram that is lost, late or there twice does no lasting
harm. The count begins where the card says that it does, so either side may start again at any time.

## The two commands

Both are datagrams of 28 bytes, in the format's version 0. All numbers are big-endian.

| Bytes | What | Value |
|---|---|---|
| 0 to 7 | The LRH, as in every command of the link | `ff ff 00 00 ff ff 00 05`: two permissive LIDs, version 0, no transport, 5 words |
| 8 to 11 | The command | 6 for `WAITS`, 7 for `CREDIT` |
| 12 to 19 | A total in bytes, 64 bits | As below |
| 20 to 27 | The GUID of the card's port, as in every datagram | |

- **`WAITS`**, from the card: "I keep to credits, and have sent so many bytes."
- **`CREDIT`**, from flightpath: "you may have sent so many bytes in all." With all bits set, `ff ff ff ff ff ff ff ff`, it is
  "there is no limit".

The older commands, 1 to 5, stay at 20 bytes and mean what they did. A reader drops a command whose length is not its own. An
older card and an older flightpath do that with these two, which is why the version is still 0.

## What counts

- **A packet counts 4 times the length field of its LRH**: from the LRH to the ICRC, without the GUID at the end of the datagram.
- **Only packets for a queue pair above 1 count**, multicast too. Management, for the queue pairs 0 and 1, is never counted
  and never waits, and nor do commands.
- **The total is of 64 bits** and starts at any number below 2^63 that the card likes, such as 0 when the driver starts. It may
  start anew with every `CONNECT`. From there a total never comes near its end, where all bits set would mean that there is no
  limit.

## What the card does

The card has `sent`, `may`, and whether it is *limited*. It begins as not limited.

1. **After each `CONNECT_ACK` it sends `WAITS`** with `sent`. Every `WAITS` leaves in order with the packets that it counts: by
   the same socket, after all that are in `sent` and before any that is not. Otherwise flightpath counts packets twice, or not
   at all, until the next one. Flightpath sends `CONNECT_ACK` about twice a second for as long as it runs, so this is all that
   is needed to say so again after any loss.
2. **On a `CREDIT`** it takes the total as `may`, also if that is lower than before, and is limited, or is not limited if all
   bits are set. It then sends what waits and fits. It ignores a `CREDIT` before its first `WAITS`.
3. **Before each packet that counts**, if it is limited: it sends the packet only if `sent + size <= may`, and otherwise holds it
   and all behind it, in order. Compare by the difference, `may - sent >= size` as signed numbers, as `may` can be below `sent`.
4. **It adds the size to `sent`** when it hands the packet to its system, also if that then drops it.
5. **While it holds something back** it sends `WAITS` again every 10 ms. This mends a `CREDIT` that was lost.
6. **If it has held something back for 3 s and no `CREDIT` came in that time**, it is not limited any more, until the next one.
   The 3 s are from when it began to hold back or from the last `CREDIT`, whichever is later, so a card that had nothing to send
   for a while stays limited. Without this rule a flightpath that was replaced by an older one would stop it for good.
7. **On `SHUTDOWN` or `DISCONNECT_ACK`** it is not limited any more. What it holds back then has the fate of any packet on a
   link that is down.

What waits should wait where the sender sees it: the send queue of the queue pair stays full, and no completion comes before
the packet is sent. A card that drops what does not fit has gained nothing. Timers of reliable connections have to bear the
wait, or start when the packet is sent: with a limit of 1 MB/s a full buffer takes 0.13 s.

## What flightpath does

- It answers **each `WAITS`** with one `CREDIT`, also where there is no limit, and then with all bits set.
- From then on it sends a `CREDIT` by itself when the card may send at least 32 KiB more than it was last told.
- It sends none to a card that has not sent `WAITS` since its last `CONNECT`.
- The total is what the card said last, with what has arrived from it since, and the room that is left in 128 KiB. So what was
  lost on the way to flightpath is given back with the next `WAITS`.
- If more comes than there is room for, it loses packets at random, as for a card that cannot wait. This happens when a
  `WAITS` and packets overtake each other on the way, and is no error of the card's. The period does not count then.
- When the cable is pulled, what waited is lost and its room is free again, and flightpath says so.

## An example

| From | Command | Total | The card then |
|---|---|---|---|
| flightpath | `CONNECT_ACK` | | |
| card | `WAITS` | 0 | |
| flightpath | `CREDIT` | 131072 | sends 31 packets of 4132 bytes, and `sent` is 128092. The next one would make it 132224, so it waits |
| flightpath | `CREDIT` | 164128 | sends 8 more, and `sent` is 161148 |
| card | `WAITS` | 161148 | asks, as 10 ms went by with something held back |
| flightpath | `CREDIT` | 172392 | sends 2 more. Two packets had left, too few to be told of without asking |

What a test on the card's side should have: the records of datagrams.txt, each rule above, a `CREDIT` that is lost, twice
there and lower than the last, a flightpath that starts again and one that never answers.
