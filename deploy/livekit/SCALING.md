# Scaling recordings

## The bottleneck

A recording is a **room-composite egress**: a headless-Chrome render of the
whole room, muxed to one MP4. It is CPU-bound — a 720p composite needs ~3-4
cores for its entire duration. Nothing else in the stack (SFU, Postgres,
Redis, the Go API) is remotely as heavy.

So **recording capacity is purely a function of egress CPU**:

```
max simultaneous recordings  ≈  total egress vCPU / 4
```

If more rooms try to record than there is egress capacity, LiveKit has no
worker to dispatch to and the backend gets `twirp error unavailable: no
response from servers`. The recording session is marked `failed` and that
meeting simply is not recorded.

## How capacity is configured

`docker-compose.yml` runs egress as a **replicated service**. Each replica is
hard-capped at 4 CPU (`deploy.resources.limits.cpus`), and the egress
CPU-cost model (`room_composite_cpu_cost: 3`) then admits exactly **one
composite job per replica**. A replica never oversubscribes its own cores, so
recording quality stays stable.

```
recording capacity = number of egress replicas
```

Set it with `EGRESS_REPLICAS` (default `10`):

```sh
# scale to N simultaneous recordings
EGRESS_REPLICAS=N docker compose up -d --scale egress=N egress
```

## Server sizing — current target: 10 simultaneous recordings

Everything runs on one host (chosen topology). Budget:

| Component                       | vCPU | RAM    |
|---------------------------------|------|--------|
| egress — 10 × (4 vCPU / 4 GB)   | 40   | 40 GB  |
| LiveKit SFU                     | 4    | 2 GB   |
| Postgres                        | 2    | 4 GB   |
| Redis                           | 1    | 1 GB   |
| Conference API (`meet`)         | 2    | 1 GB   |
| CapRover + nginx + system       | 2    | 2 GB   |
| Headroom                        | ~10  | ~10 GB |
| **Total**                       | **~64** | **~64 GB** |

**Provision: 64 vCPU, 64 GB RAM (96 GB comfortable), 200 GB NVMe SSD,
1 Gbps network.**

- **NVMe is required.** Egress writes the MP4 to local disk before uploading
  to S3 (a 1-hour composite is ~1 GB), and Chrome + GStreamer are disk-IO
  sensitive. Spinning disk or throttled cloud volumes cause dropped frames.
- The current production box is **4 vCPU** — it can hold exactly **one**
  recording. Reaching 10 means provisioning a new host and migrating the
  CapRover apps + the `conference-livekit` compose project + the Postgres
  volume onto it.

## The one-box trade-off

Egress and the SFU share a host. A CPU spike from recordings can starve the
SFU, which is latency-sensitive — that shows up as jitter in live calls.

Mitigations already in place / available:

- Each egress replica is **hard-capped at 4 CPU**, so 10 replicas use at most
  40 vCPU — on a 64-vCPU box, 24 vCPU stay guaranteed for the SFU and the
  rest. Do not raise `EGRESS_REPLICAS` past `floor((vCPU - 24) / 4)`.
- Optional: pin egress off the SFU's cores with `cpuset` so the two never
  compete for the same physical cores.

If call quality ever degrades under recording load, the clean fix is to move
egress to its own machine(s) — egress only needs Redis + the SFU's WS URL, so
it relocates without touching the API.

## Verifying capacity

- `docker compose ps` — every `egress` replica should be `Up (healthy)`.
- A recording was lost if you see, in the `meet` app logs:
  `auto-start recording on join ... no response from servers`,
  or a `recording_sessions` row with `status = 'failed'`.
- Rule of thumb: keep `EGRESS_REPLICAS` ≥ your real peak of simultaneous
  recorded meetings, plus 1-2 spare. Bumping it is the one-liner above —
  provided the host still has the cores.
