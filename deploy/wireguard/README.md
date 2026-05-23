# WireGuard tunnel — M1 ↔ recording boxes

Private mesh between the live-call host (M1) and the recording host(s) (M2,
future M3). Services on the recording boxes reach Postgres and the LiveKit
SFU on M1 over `10.13.13.0/24`, never over the public internet.

Subnet `10.13.13.0/24` is chosen to avoid the docker bridge (`172.17/16`,
`172.18/16`) and the captain swarm overlay (`10.0.0.0/24`, `10.0.1.0/24`).

| Host | Role                                                                    | WG IP        |
|------|-------------------------------------------------------------------------|--------------|
| M1   | CapRover + Postgres + Redis + meet + SFU + egress (capture) + render-worker (shared queue) | `10.13.13.1` |
| M2   | egress (capture) + render-worker — primary render capacity              | `10.13.13.2` |
| M3   | (future) extra render workers                                           | `10.13.13.3` |

Render workers on both boxes claim from the shared Postgres queue; M1
contributes spare cycles when live calls aren't peaking, M2 carries the bulk.

## Status — live

Tunnel is up between M1 and M2. `ping 10.13.13.2` from M1 returns in ~1 ms.

```
M1 (146.185.235.152) ──── wg0/UDP 51820 ──── M2 (146.185.235.222)
   10.13.13.1                                   10.13.13.2

M1 public key : Q3aIyMWdJRk8YtLLIZBQrItB47yr3HemqiARFbTTTTc=
M2 public key : vPgAjyCKyde0RGBMsGKxnyerVIV2vfMNx6z+9d88+Bs=
```

Both `wg-quick@wg0` services are enabled and start on boot. Configs live at
`/etc/wireguard/wg0.conf` on each host.

## How it was set up — for the record / disaster recovery

### M1

```sh
apt update && apt install -y wireguard
mkdir -p /etc/wireguard && cd /etc/wireguard && umask 077
wg genkey | tee m1.key | wg pubkey > m1.pub

cat > /etc/wireguard/wg0.conf <<CFG
[Interface]
Address     = 10.13.13.1/24
ListenPort  = 51820
PrivateKey  = $(cat m1.key)

[Peer]
PublicKey  = <M2_PUBLIC_KEY>
AllowedIPs = 10.13.13.2/32
CFG

systemctl enable --now wg-quick@wg0
```

### M2

```sh
apt update && apt install -y wireguard
mkdir -p /etc/wireguard && cd /etc/wireguard && umask 077
wg genkey | tee m2.key | wg pubkey > m2.pub

cat > /etc/wireguard/wg0.conf <<CFG
[Interface]
Address    = 10.13.13.2/24
PrivateKey = $(cat m2.key)

[Peer]
PublicKey           = Q3aIyMWdJRk8YtLLIZBQrItB47yr3HemqiARFbTTTTc=
Endpoint            = 146.185.235.152:51820
AllowedIPs          = 10.13.13.0/24
PersistentKeepalive = 25
CFG

systemctl enable --now wg-quick@wg0
```

### Verify

```sh
wg show               # both ends should show a peer + recent handshake
ping -c 3 10.13.13.2  # from M1
ping -c 3 10.13.13.1  # from M2
```

## Firewall

UDP/51820 needs to be reachable between M1 and M2.

- If the VPS provider has its own firewall (Hetzner Cloud, DO, etc.): allow
  `51820/udp` between the two hosts there.
- Host iptables on M1 is currently open (no ufw, no INPUT rules); if that
  changes, add an explicit rule pinned to M2's public IP.

## Exposing M1 services to M2 over WG

M2 needs to reach **Postgres** and the **LiveKit signaling port (7880)**.
Neither is published on M1 today — both live inside Docker overlay networks.

Cleanest approach (deferred to deploy phase): publish them bound to M1's WG
IP only, e.g. add to the relevant docker-compose:

```yaml
# captain Postgres — bind to WG IP only, NOT to 0.0.0.0
ports:
  - "10.13.13.1:5432:5432"
# conference-livekit livekit-server — same idea
ports:
  - "10.13.13.1:7880:7880"
```

This keeps services off the public internet while making them reachable from
M2 by stable name. Not yet applied — done as part of the recording-box
rollout when M2 is up.
