# Tunnels between computers (`persona-node net`)

Who this serves: people who work with Agents and terminals across several of their own computers (Agents / advanced users).
Tunnels between computers are a command-line feature of `persona-node` (and `personad` runs the same commands through
`server/internal/nodecmd/net.go`); phase 1 adds no app UI.

## What it is

When your computers are on different networks (home, a cloud host, a laptop on the road), every computer already has a
connection to its manager through Persona Link (`docs/operations/link.md`) or SSH. `persona-node net` carries TCP
connections from one of your computers to a loopback port on another over those existing connections.

The manager bridges the two nodes' streams in memory using the same `streams.Mux` mechanism as port forwarding
(`docs/operations/ports.md`), rewriting stream IDs between the two ends. Nothing requires root privileges, a kernel TUN
device, or a new listening port on the internet, and the hub carries none of the tunnel bytes.

The wire protocol, limits, and state machine are specified in `docs/protocol/protocol.md` ("Tunnels between computers
(net.*)") and `server/internal/nodeproto/net.go`.

## Boundaries

Every policy check is decided on the manager from the hub's configuration (never from `node.info`) and re-checked on
the target node before it dials:

- **Target loopback only.** A tunnel can reach only `127.0.0.1` or `::1` on the target computer. The target dialer
  accepts only a port number—never a host—and tries `127.0.0.1` then `::1`. A tunnel cannot pivot to other hosts on the
  target's LAN.
- **Exposed port list is empty by default.** Each computer controls its own allow-list of loopback ports in
  `~/.persona/net-expose.json` (mode `0600`, at most 64 ports; managed by `server/internal/node/netdiag/net_expose.go` and
  `persona-node net expose`). Without a file, or if the file cannot be read, nothing is exposed. The target node reports
  its list to the manager (`net.exposed`) and checks the file again before accepting each tunnel.
- **Pending and offline computers are cut off both ways.** A computer waiting to be confirmed (`pending`, or while the
  hub has not reported the pending list) or an offline computer can neither initiate nor receive tunnels.
- **Trust labels are not a tunnel gate.** Tunnels only reach ports the target explicitly exposes on loopback, so a
  computer's trust label (personal or work) is not used to refuse or cut them (#18462).
- **Live tunnels end immediately on policy or link changes.** Active tunnels are cut at once when either computer
  becomes `pending`, is removed from the hub configuration (`net_removed`), goes offline, or has the credential of its
  live link revoked (`net_credential_revoked`). Removing a port from a computer's exposed list also ends live tunnels to
  that port on that computer. When a computer's configuration entry changes, the manager may connect to it again; its
  live tunnels then end with that connection (`net_offline`) and can be opened again at once.
- **Dedicated limits.** At most 16 concurrent tunnels per computer (counting both initiated and accepted ends) and 64
  per manager (`nodeproto.NetMaxTunnelsPerComputer`, `nodeproto.NetMaxTunnels`). Tunnels are counted separately from
  the hub's 64 forwarded-port streams per computer, so they never starve app previews or remote screens.
- **Private local entry points.** `net forward` and `net socks` listen only on a loopback address (`127.0.0.1`, `::1`,
  or `localhost` bound as `127.0.0.1`) and accept a connection only after verifying the connecting socket belongs to the
  same OS user:
  - **Linux**: checks `/proc/net/tcp` and `/proc/net/tcp6` for the client's `ESTABLISHED` socket (local = client
    address, remote = listener address) and compares its UID with `os.Getuid()`.
  - **macOS**: runs `lsof -nP -a -u <uid> -iTCP -sTCP:ESTABLISHED -Fn` and accepts only when the client's end
    (`<client>-><listener>`) is present.
  - **Other systems (including Windows)**: `net forward` and `net socks` fail closed and refuse to start. Use
    `net ssh-proxy` instead, which uses stdio and `node.sock` (mode `0600`) and works everywhere.
  - Any lookup failure or missing entry fails closed and refuses the connection.

## Managing exposed ports (`net expose`)

On the computer you want to reach, declare the loopback ports your other computers may connect to:

```sh
# Show currently exposed ports (empty by default)
persona-node net expose

# Expose SSH (22) and a local web service (8080)
persona-node net expose 22 8080

# Remove one or more ports (removing an unlisted port is not an error)
persona-node net expose --remove 8080

# Add and remove in one command
persona-node net expose 5432 --remove 8080 3000
```

`net expose` reads and atomically writes `~/.persona/net-expose.json` directly, so it works even while the resident node
is stopped. After saving, it notifies the local node over `node.sock` (`net.expose`) so the running node reloads the
file, reports the updated list to the manager, and cuts live tunnels to removed ports. If no local node answers, it
prints a notice on stderr that the file was saved and will be read when the node starts.

## Listing reachable computers (`net ls`)

List the other confirmed computers on your manager, whether they are online, and the loopback ports each
exposes:

```sh
persona-node net ls
```

Example output:

```text
ID   NAME       ONLINE  PORTS
box  Build Box  yes     22,8080
lab  Lab Host   no      -
```

Computers waiting to be confirmed are omitted. Running `net ls` from a pending computer is refused with `net_pending`.

## Using the three tunnel commands

Machine arguments are case-insensitive machine IDs (sent lower-cased). A trailing `.persona` suffix is stripped so the
same `<machine>.persona` names work across SSH, `forward`, and `socks`.

### 1. SSH over a tunnel (`net ssh-proxy`)

`net ssh-proxy <machine>[.persona] [port]` (default port `22`) connects stdio to the remote loopback port over
`node.sock`, propagating stdin EOF with `CloseWrite` so half-closed SSH sessions drain cleanly. Nothing except the
tunnel's bytes is written to stdout.

Add this block to `~/.ssh/config`:

```sshconfig
Host *.persona
    ProxyCommand persona-node net ssh-proxy %h %p
```

Then connect directly by machine ID:

```sh
ssh box.persona
scp report.txt box.persona:/tmp/
```

### 2. Local TCP port forwarding (`net forward`)

`net forward <machine>:<port> --listen <addr>:<port>` binds a local loopback listener (`--listen` is required) and
opens a tunnel for each accepted same-user connection:

```sh
persona-node net forward box:8080 --listen 127.0.0.1:18080
```

Only `127.0.0.1`, `::1`, and `localhost` (bound as `127.0.0.1`) are accepted for `--listen`; wildcard addresses
(`0.0.0.0`, `[::]`), LAN addresses, and other host names are rejected as usage errors. If one connection is refused by
the manager or the same-user check, `net forward` closes only that connection, logs one line on stderr, and keeps
listening until interrupted with `SIGINT` or `SIGTERM`.

### 3. Local SOCKS5 proxy (`net socks`)

`net socks [--listen <addr>:<port>]` starts a loopback-only, same-user SOCKS5 (RFC 1928) proxy (default
`127.0.0.1:1080`) that tunnels only `<machine_id>.persona:<port>`:

```sh
persona-node net socks --listen 127.0.0.1:1080
```

In another terminal, use `--socks5-hostname` (so the hostname is sent to the proxy instead of resolved locally):

```sh
curl --socks5-hostname 127.0.0.1:1080 http://box.persona:8080/
```

SOCKS5 restrictions (enforced locally in `server/internal/nodecmd/net_socks.go` without contacting the node or manager):

- **Authentication**: the greeting must offer method `0x00` (no authentication), otherwise the server replies `05 FF`
  and closes.
- **Command**: only `CONNECT` (`0x01`) is supported; `BIND` (`0x02`) and `UDP ASSOCIATE` (`0x03`) receive reply `0x07`.
- **Address type**: only domain names (`0x03`) are accepted; IPv4 (`0x01`) and IPv6 (`0x04`) receive reply `0x08`.
- **Domain format**: only `<machine_id>.persona` with a single label of ASCII letters, digits, `-`, or `_`
  (case-insensitive) and port `1`–`65535` is accepted. Any other name (`example.com`, `box.persona.evil`, `a.b.persona`)
  or port `0` receives reply `0x02` immediately without contacting the node.

## Audit

Every `net.dial` attempt that reaches the manager—accepted or refused—is recorded in the manager's `net_tunnel_audit`
table (`server/internal/db/net_tunnel_audit.go`) and logged as a line in the manager's log. Each row records the tunnel
ID, start and end timestamps, source and target machine IDs, target port, command (`via`: `ssh-proxy`, `forward`, or
`socks`), bytes transferred in each direction (`bytes_out` from initiator to target, `bytes_in` back), state (`open`,
`done`, `refused`, `cut`, or `failed`), and any refusal or cut code and message.

Where to inspect the audit:

- **From any of your computers (its own rows, newest first)**:

  ```sh
  persona-node net audit
  persona-node net audit --limit 25
  ```

  `--limit` accepts `1`–`500` (default `100`).

- **From a signed-in full device (HTTP API)**:

  ```text
  GET /api/v1/net/audit?machine=<machine_id>&limit=<1-500>
  ```

  Omitting `machine` returns recent rows across the manager; passing `machine` filters to rows where that computer is
  either end. Read-only devices receive `403`.

- **In the manager's log**: each refusal, open, and close/cut event writes a log line alongside the database row.

## Refusal and cut codes

On a refusal, `persona-node net` prints `persona-node net: <message> (<code>)` on stderr and exits `1` (usage errors
exit `2`). The message is the manager's sentence unchanged. In `net socks`, refusal codes map to RFC 1928 reply bytes:

| Code | SOCKS5 reply | Meaning | What to do |
| --- | --- | --- | --- |
| `net_not_exposed` | `0x02` | Target port is not in the target's `net-expose.json`. | Run `persona-node net expose <port>` on the target computer. |
| `net_work` | `0x02` | No longer produced (#18462); only an older manager sends it, for a computer marked `trust: "work"`. | Update the manager. |
| `net_pending` | `0x02` | Either computer is waiting to be confirmed, or the hub has not reported pending status yet. | Confirm the computer in Persona and retry once connected. |
| `net_same_computer` | `0x02` | Initiator and target are the same computer. | Connect directly to `127.0.0.1:<port>` locally instead of tunneling. |
| `net_limit` | `0x02` | Limit reached (16 tunnels per computer or 64 per manager). | Close idle tunnels or wait for existing ones to finish. |
| `net_bad_request` | `0x02` | Malformed request (invalid port, `via`, or stream version). | Check the command arguments and ensure `persona-node` is up to date. |
| `net_offline` | `0x04` | Target computer is not currently connected to the manager. | Bring the target's Persona Link / node online and retry (`persona-node net ls`). |
| `net_unknown_machine` | `0x04` | This manager has no computer with that machine ID. | Check the exact machine ID with `persona-node net ls`. |
| `net_port_closed` | `0x05` | Nothing is listening on `127.0.0.1:<port>` or `[::1]:<port>` on the target. | Start the service on the target computer's loopback interface. |
| `net_outdated` | `0x01` | A node or the manager does not announce `net_tunnel_v1`. | Upgrade `persona-node` and the manager so both sides support tunnels. |
| `net_failed` | `0x01` | Target timed out answering `net.accept`, or a transport error occurred. | Check node and manager logs and retry. |
| `net_removed` | — | Cut code: a computer was removed from the hub configuration while the tunnel was open. | Re-add the computer if removal was unintended. |
| `net_credential_revoked` | — | Cut code: the credential for either computer's live link was revoked. | Re-pair the computer with a new credential if appropriate. |
| `net_manager_restart` | — | Cut code: the manager stopped while the tunnel was open (closed on next start). | Reconnect once the manager is back up. |

## What phase 1 does not do

- **No binary data plane yet**: tunnel payloads travel inside `streams.Mux` JSON-RPC stream frames (Base64-encoded),
  which adds framing overhead for bulk transfers; a binary data path is deferred to a later phase.
- **No app UI**: tunnels and the audit table are command-line and HTTP API only in phase 1.
- **No direct peer-to-peer connections**: all phase 1 traffic bridges through the manager; optional direct P2P /
  userspace WireGuard paths between computers are out of scope.
- **No LAN pivoting**: targets dial loopback only.
- **No `net forward` / `net socks` on platforms without same-user socket verification**: Windows and other non-Linux /
  non-macOS systems refuse to start local listeners; use `net ssh-proxy` there.
