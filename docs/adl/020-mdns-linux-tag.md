# ADR-020: The pure `internal/mdns` package carries the linux build tag

- Status: Accepted (Adopted)
- Date: 2026-12-26

## Status

Accepted.

## Context

`internal/mdns` shapes DNS replies and imports only the standard library and
`github.com/miekg/dns`; nothing in it is Linux-specific. Every other file in
the repo carries `//go:build linux` because `main.go` uses
`golang.org/x/sys/unix` and the integration suite runs in a Linux container.

Should the pure package keep the same tag, or be the one untagged package so it
can build and test on any host?

## Decision

Tag `internal/mdns/mdns.go` and `internal/mdns/mdns_test.go` with
`//go:build linux`, matching every other file in the repo.

The single rule "every Go file in this repo is Linux-only" is worth more than
the portability, because the portability is unused: there is no host test that
runs `internal/mdns` outside the container, and a package that silently builds
elsewhere invites wiring it into a non-Linux path that CI does not exercise.

## Consequences

Positive: one rule to know; no file that behaves differently from its
neighbours.

Negative: `internal/mdns` cannot be `go test`ed on a non-Linux host. The tag
is the only thing needed to remove: if a host test is ever wanted, drop
`//go:build linux` from both files of the package and nothing else changes.
