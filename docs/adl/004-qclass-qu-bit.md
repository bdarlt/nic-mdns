# ADR-004: Validate Qclass, honour the QU bit

- Status: Accepted (Adopted)
- Date: 2026-12-06

**Y-statement:** In the context of parsing incoming mDNS queries, facing
`Qclass` packing both class and the unicast-requested bit into 16 bits, we
decided for masking `Qclass` with `0x7fff` and treating bit `0x8000` as the QU
flag, answering only `INET` and `ANY` class queries, and neglected matching on
`Name` and `Qtype` alone, to achieve correct class handling and unicast replies,
accepting a little extra bit-twiddling per query, because the original code
would answer CHAOS-class queries and could not tell a caller that wanted a
unicast reply.
