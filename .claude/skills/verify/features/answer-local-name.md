# Answer the local name

A machine on the link asks for a hostname this responder publishes, and gets back
that hostname's address on the interface the question arrived on, in a reply the
asker's resolver accepts without further work.

## Sub-features

- `answer-legacy-a` an A query from an ephemeral port is answered unicast, with
  the query ID and question echoed and the TTL capped at `legacyTTL`.
- `answer-case` the name comparison is lowercased, so `HOME.local.` matches
  `home.local.`.
- `answer-any` an ANY query for a published name is answered with an A record
  and an NSEC record.
- `answer-aaaa-nsec` an AAAA query is answered at once with an NSEC record
  whose Type Bit Map holds only A, so a resolver waiting on IPv6 does not
  time out. See `docs/adl/017-nsec-negative-aaaa.md`.
- `answer-multicast` a query from port 5353 is answered in the multicast shape,
  ID 0 and no question section.

## How to get to it (user POV)

- Any app using the system resolver, by resolving a published name such as
  `getent hosts home.local`, which needs `libnss-mdns` on the target.
- An mDNS-aware application or library sending an A query to `224.0.0.251:5353`.
- `avahi-resolve -n home.local`, which sends from port 5353.

The published names are the keys of `mdns.Config.Hosts` in `newConfig()` in `main.go`.

## Driving it with lab.sh

Preconditions:

- `lab.sh doctor` exits 0.
- `LAB_RUN` is set to a value this run owns.

- **Legacy A query.** Ask for a published name. Run
  `bash .claude/skills/verify/scripts/lab.sh query home.local`, then
  `echo "exit $?"`. Exit is `0` and the JSON has `"authoritative": true`,
  `"id"` equal to `16962` (the ID `mdnsq` sends), one answer with `"type": 1`,
  `"class": 1`, `"cache_flush": false`, `"ttl": 10`, and `"a"` equal to the
  interface address. `"question"` holds `home.local. type=1 class=0x0001`.
- **Case insensitivity.** Run
  `bash .claude/skills/verify/scripts/lab.sh query HOME.local`. The same single
  answer comes back.
- **ANY query.** Run
  `bash .claude/skills/verify/scripts/lab.sh query books.local ANY`. Two answers
  come back in `[A, NSEC]` order, question echoed as type 255.
- **AAAA query.** Run
  `bash .claude/skills/verify/scripts/lab.sh query home.local AAAA`. Exit is `0`
  and the JSON holds exactly one answer with `"type": 47`,
  `"type_bit_map": [1]`, `"next_domain": "home.local."`, `"class": 1`,
  `"cache_flush": false`, `"ttl": 10`, no `"a"` field, and no answer of type
  28. `"question"` holds `home.local. type=28 class=0x0001`.
- **Every published name answers.** Loop over the keys of `mdns.Config.Hosts` and query each
  one at A and AAAA. Read the keys from source, do not retype them by hand:
  `sed -n '/Hosts: map\[string\]struct{}{/,/^\t\t\t},/p' main.go`. Every key must
  return exit 0 for both types. `TestVhostsMatch` also pins this in the unit
  suite.
- **Corroborate in the log.** Run `bash .claude/skills/verify/scripts/lab.sh logs`.
  The log holds a `query received` line for the name and a `unicast reply` line
  naming the same answer address.
- **Proof.** Save the reply, the log, and the commit:
  `out=.verify/evidence/$LAB_RUN/answer-local-name && mkdir -p "$out"`,
  `bash .claude/skills/verify/scripts/lab.sh query home.local > "$out/reply.json"`,
  `bash .claude/skills/verify/scripts/lab.sh logs > "$out/responder.log"`,
  `git rev-parse HEAD > "$out/head.txt"`.

## Gotchas

- The TTL for this path is 10, not `ttl` (120). A legacy resolver does not keep
  an mDNS cache, so RFC 6762 section 6.7 caps it. A reply carrying 120 on this
  path is a conformance failure, not a pass.
- `cache_flush` must be false here. The bit is only set for full mDNS
  participants.
- The AAAA reply carrying an NSEC is a pass, not a miss. An IPv4-only responder
  is authoritative for the name, so RFC 6762 section 6.1 requires the negative
  answer; silence is what makes an Android resolver wait and the first page load
  fail. `type_bit_map` must be `[1]` alone: section 6.1 also says a synthesized
  NSEC record MUST NOT have the NSEC bit set.
- `"reply_source"` is the address the reply came from, port 5353, which is how
  you tell the responder answered rather than some other host on the link.
- Headless. There is no browser and no CLI to click; the drive is the query.
