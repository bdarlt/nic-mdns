# Answer the local name

A machine on the link asks for a hostname this responder publishes, and gets back
that hostname's address on the interface the question arrived on, in a reply the
asker's resolver accepts without further work.

## Sub-features

- `answer-legacy-a` an A query from an ephemeral port is answered unicast, with
  the query ID and question echoed and the TTL capped at `legacyTTL`.
- `answer-case` the name comparison is lowercased, so `HOME.local.` matches
  `home.local.`.
- `answer-any` an ANY query for a published name is answered with an A record.
- `answer-multicast` a query from port 5353 is answered in the multicast shape,
  ID 0 and no question section.

## How to get to it (user POV)

- Any app using the system resolver, by resolving a published name such as
  `getent hosts home.local`, which needs `libnss-mdns` on the target.
- An mDNS-aware application or library sending an A query to `224.0.0.251:5353`.
- `avahi-resolve -n home.local`, which sends from port 5353.

The published names are the keys of `vhosts` in `main.go`.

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
  `bash .claude/skills/verify/scripts/lab.sh query books.local ANY`. The same
  single A answer comes back, with the question echoed as type 255.
- **Every published name answers.** Loop over the keys of `vhosts` and query each
  one. Read the keys from source, do not retype them by hand:
  `sed -n '/^var vhosts/,/^}/p' main.go`. Each key must return exit 0. Names whose
  key lacks the trailing dot, such as `glances.local`, do not answer.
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
- `"reply_source"` is the address the reply came from, port 5353, which is how
  you tell the responder answered rather than some other host on the link.
- Headless. There is no browser and no CLI to click; the drive is the query.
