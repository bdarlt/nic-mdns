# Unanswered queries

The responder stays quiet when it should. A query for a name it does not publish,
a record type it does not serve, or a packet that is a response gets no reply, so
the link is not polluted with wrong answers.
## Sub-features

- `ignore-unpublished` a query for a name outside `mdns.Config.Hosts` gets no reply.
- `ignore-other-types` SRV and PTR queries get no reply, even for a published
  name. AAAA is no longer in this list: it is answered with an NSEC negative
  record, see [`answer-local-name.md`](./answer-local-name.md).
- `ignore-responses` an incoming packet with the response bit set is ignored.
- `ignore-malformed` an undecodable packet is dropped without a reply or a crash.

## How to get to it (user POV)

- Any mDNS peer on the link. Wrong answers are what a user sees as a name
  resolving to the wrong machine.

## Driving it with lab.sh

Preconditions:

- `lab.sh doctor` exits 0.
- The responder log is flushed for this check:
  `bash .claude/skills/verify/scripts/lab.sh logs | wc -l`, note the count.

- **Unpublished name.** Run
  `bash .claude/skills/verify/scripts/lab.sh query other.local`, then
  `echo "exit $?"`. Exit is `3` and the JSON-free output says
  `no reply within 3s`. The log gains a `name not configured` line.
- **Unsupported type.** `mdnsq` sends A, AAAA, NSEC and ANY only, so send an
  SRV query another way, for example
  `avahi-browse -t _http._tcp` inside the container. No reply arrives for a
  published name at type SRV, and the log holds `query received` for
  `type=SRV` with no `unicast reply` after it.
- **Response ignored.** A second responder must not answer the first. Start a
  second copy in the same container with `nic-mdns -log-level=debug` on an
  interface the first does not serve, and confirm the first logs
  `ignoring response packet` when the second speaks. If that is impractical, at
  minimum confirm the log has no reply line for a packet whose `msg.Response` is
  true.
- **Malformed packet.** Send random bytes to `224.0.0.251:5353` from a throwaway
  sender and confirm the responder logs `malformed packet` and stays alive, with
  `lab.sh doctor` still exiting 0.
- **Proof.** Save the miss and the log slice for it:
  `out=.verify/evidence/$LAB_RUN/unanswered && mkdir -p "$out"`,
  `bash .claude/skills/verify/scripts/lab.sh query other.local > "$out/miss.txt" 2>&1; echo $? > "$out/miss.exit"`,
  `bash .claude/skills/verify/scripts/lab.sh logs > "$out/responder.log"`.

## Gotchas

- A timeout is the pass condition here, which is the opposite of every other
  feature. Read the exit code as data, never as a failure to retry.
- `other.local` may genuinely be answered by some other host on the network. Check
  `reply_source`. A reply from anywhere other than this container is not a
  failure of this responder.
- The name match is exact against `mdns.Config.Hosts`. Every key there is a lowercase FQDN
  with a trailing dot, and `TestVhostsMatch` fails the build if one is not, so a
  published name that does not answer points at the matching code, not the map.
- Success for the malformed case means the process is still alive. Check
  `lab.sh doctor`, not only the absence of an error in the sender.
