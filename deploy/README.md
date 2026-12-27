# Deployment

`nic-mdns.service` runs the responder as an unprivileged, dedicated user that
retains only the one capability it needs.

## Install

```sh
# 1. Build on the target (or cross-compile and copy the binary)
cd /path/to/nic-mdns
/usr/local/go/bin/go build -o nic-mdns .

# 2. Install the binary and docs
sudo install -m 0755 nic-mdns /usr/local/bin/
sudo install -d /usr/local/share/doc/nic-mdns
sudo cp -r docs /usr/local/share/doc/nic-mdns/

# 3. Create the dedicated service account
sudo useradd --system --no-create-home --shell /usr/sbin/nologin nic-mdns

# 4. Install and start the unit
sudo install -m 0644 deploy/nic-mdns.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now nic-mdns
```

## Verify

```sh
systemctl status nic-mdns
journalctl -u nic-mdns -f      # expect two "listening" lines, one per NIC
getent hosts home.local        # the real test; requires libnss-mdns
```

Startup output should show one `level=INFO msg=listening` line per interface in
`config.interfaces`, each with that NIC's IPv4 address.

## When it does not work

**`socket setup failed ... operation not permitted`** — the `CAP_NET_RAW`
capability did not survive to the process. Check:

```sh
systemctl show nic-mdns -p AmbientCapabilities -p User -p MainPID
sudo getpcaps $(systemctl show nic-mdns -p MainPID --value)
```

`CapEff` must include `cap_net_raw`. See gotchas.md section 5 for why
`SO_BINDTODEVICE` needs it.

**`listening ... ip=none`** — the NIC has no IPv4 address yet. On a box where
`wlan0` comes up late, this is normal at boot; the responder re-reads the address
on every query, so no restart is needed once DHCP completes.

**Resolution fails but the service is running** — another responder is claiming
the name. `avahi-daemon` owns `.local` by default; see gotchas.md section 6.

**`dig @224.0.0.251` times out** — expected. `dig` is not a valid mDNS test.
See gotchas.md section 7.

## Why not `User=nobody`

`nobody` (uid 65534) is shared by every unprivileged service on the system.
systemd warns about it, and the warning is correct: any process running as
`nobody` can signal or interfere with this one. A dedicated `nic-mdns` account
avoids the shared-identity problem and silences the warning legitimately.

## Coexistence with Avahi

If `avahi-daemon` is running, disable it or accept that it wins name conflicts
over `.local`:

```sh
sudo systemctl disable --now avahi-daemon.socket avahi-daemon.service
```

Note that `libnss-mdns` still performs its own lookup without the daemon, so
`getent hosts` may keep working after Avahi is stopped.

## Stopping and restarting

There is no signal handler yet (see ADR-010 in `docs/adl/README.md`), so
SIGTERM terminates the process and the kernel closes the socket. `SO_REUSEPORT`
plus the responder's built-in 5-second retry means a fast restart recovers
cleanly.
