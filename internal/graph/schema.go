// SPDX-License-Identifier: Apache-2.0

package graph

// Schema is what can be asked, in the language of GraphQL. New holds the types of this package to it.
const Schema = `schema {
  query: Query
}

"""
The networks of a run, by the names of their files. They can be asked and not changed. Every field that leads to another part
has one there that leads back. What is not so, or nobody knows, is null.
"""
type Query {
  "Every network, by name."
  networks: [Network!]!
  "The network of a name, null for none. So are all that take a name."
  network(name: String!): Network
  "Every enclosure, by name."
  enclosures: [Enclosure!]!
  enclosure(name: String!): Enclosure
  "The switches, by name."
  switches: [Enclosure!]!
  "The hosts, by name: with cutOff, those alone that have no link up."
  hosts(cutOff: Boolean): [Enclosure!]!
  "Every link, in the order of the files: with up, those alone that are so."
  links(up: Boolean): [Link!]!
  "The link of a name, which is its 'a' end, as 'host-1/eth0'."
  link(a: String!): Link
  "The port of a name, as 'leaf-1/swp1'."
  port(name: String!): Port
  "What somebody made wrong in a network and nobody mended."
  faults: [Fault!]!
}

"One network as it runs. An NVLink network is a domain, and an InfiniBand one a subnet."
type Network {
  name: String!
  "'ethernet', 'infiniband' or 'nvlink'."
  kind: String!
  "Where it is in its life."
  phase: String!
  "Why it failed, in one that is 'failed'."
  reason: String
  "How often it failed in this run."
  failures: Int!
  "What went wrong by itself and is tried again."
  trouble: String
  "The address of NMX-C, of a domain."
  nmxc: String
  "The address of UFM's API, of a subnet."
  ufm: String
  links(up: Boolean): [Link!]!
  "Those with a cable of it."
  enclosures: [Enclosure!]!
  faults: [Fault!]!
}

"A host or a switch."
type Enclosure {
  name: String!
  switch: Boolean!
  "Whether it has power at its ports."
  powered: Boolean!
  "How often it has got power since the start."
  life: Int!
  "The guest of one that QEMU runs, null for the others."
  device: Device
  "Whether none of its links is up."
  cutOff: Boolean!
  networks: [Network!]!
  "Every port of it, by name."
  ports: [Port!]!
  "The links that have a plug at it, in the order of the files."
  links: [Link!]!
  "Those of its networks that are of it."
  faults: [Fault!]!
}

"The guest of an enclosure that QEMU runs."
type Device {
  "off, booting, ready, halted or failed. Its cables have no carrier unless it is ready."
  state: String!
  accelerator: String
  "The unix socket of its console."
  console: String
  "Its forwarded ports, by name."
  management: [Forward!]!
}

"A port of a device, and where it is reached."
type Forward {
  name: String!
  address: String!
  "tcp or udp."
  protocol: String!
}

"A port of an enclosure."
type Port {
  "As 'leaf-1/swp1'."
  name: String!
  enclosure: Enclosure!
  "The link whose cable is meant for it."
  cable: Link
  "The link whose plug is in it now."
  plugged: Link
  "The port at the other end of the cable that is plugged in."
  peer: Port
  "The GUID of the port of a card in InfiniBand."
  guid: String
  network: Network
}

"A cable and the two ports that it is meant for."
type Link {
  "The end that names the link."
  a: Port!
  b: Port!
  "The port that the plug of 'b' is in, which is 'b' unless somebody moved it."
  at: Port!
  "Whether the cable is in, its network follows it to where the plug is, and both ends have power."
  up: Boolean!
  "Whether the cable is pulled."
  out: Boolean!
  "What keeps it down."
  why: [Cause!]!
  "The part of the frames that is lost, each way."
  loss: Float!
  "How long a frame takes, each way, as '2ms'."
  delay: String!
  network: Network!
}

"One thing that keeps a link down."
type Cause {
  cause: String!
  "Of no-carrier: what is known of the other end, which another program has."
  value: String
  "The enclosure at whose end it is, null where it is between the two."
  enclosure: Enclosure
}

"Something wrong in a network that is not in a cable."
type Fault {
  kind: String!
  "Which one, where a network has more than one of the kind."
  of: String
  network: Network!
  "The switch that it is of, for one that is of a switch."
  enclosure: Enclosure
}
`
