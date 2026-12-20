# Performance and tuning

How to size a server, what limits throughput, and which settings to change.
The figures come from [BENCHMARKS.md](BENCHMARKS.md), measured on one
development machine with a synthetic workload. They are a guide for
choosing and comparing, **not a capacity guarantee**. Measure on your own
server before relying on a number.

## Deployment profiles

A profile (`deploy/profiles/<name>.env`) sets container memory limits, Go
memory limits, worker counts, read connections, the Postfix process limit
and log rotation. Choose it with `make up PROFILE=<name>`.

| | 1gb (constrained) | 2gb (recommended) | 4gb (headroom) |
|---|---|---|---|
| Server | 1 GB RAM, 1 vCPU | 2 GB RAM, 1–2 vCPU | 4 GB RAM, 2–4 vCPU |
| Sum of container memory limits | 512 MiB | 800 MiB | 1,280 MiB |
| Idle memory, all four containers | 82 MiB | 83 MiB | 79 MiB |
| Mail stored, 1,000-message burst | 125 msg/s | 183 msg/s | 302 msg/s |
| Inbox polling clients passed (refresh every 1–3 s) | 1,000 | 2,000 | 2,000 |
| API p95 under mixed load (≈172 req/s) | 4.8 ms | 3.8 ms | 3.6 ms |
| Live-update streams | 2,000 (the cap) | 2,000 (the cap) | 2,000 (the cap) |

**The 1gb profile is a constrained configuration.** It works, and passed
every functional and load phase, but leaves little room: keep swap on,
expect slower builds, and watch memory. Polling at 2,000 clients failed
there (p95 0.7–7.9 s) while 2gb passed.

**Translating to real users.** The polling test refreshes every 1–3 s; a
real browser polls every 15 s only when live updates are unavailable, and
otherwise holds one idle stream that costs the API about 44 KiB and almost
no CPU. So the request rates above are far higher than the same number of
real visitors produce. Mail volume is more likely to matter than visitors.

**Differences from a VPS.** The benchmark host's cores are faster than a
typical shared vCPU, its disk is a local SSD, and traffic came from the
same machine without TLS. Expect lower throughput per CPU on a VPS.

## What limits throughput

| Workload | Limited by | Signal in the console |
|---|---|---|
| Incoming mail | CPU (Postfix most, then the mailer and the API) and Postfix's `in_flow_delay` back-pressure | *Mail flow*: delivery p95, queue depth |
| Large attachments | Disk and CPU; memory stays flat because attachments are streamed through temporary files | Queue age |
| Many visitors polling | CPU in Caddy and the API | API latency p95 |
| Database writes | The single SQLite writer (every write is serialised) | *Database*: write waits |
| Live-update streams | The 2,000-stream cap per API process | *Live streams* |

Database writes were not the bottleneck in any measured phase: the writer
waited 3–509 times in total across all phases, for 15–912 ms altogether.

## Tuning settings

Change these in a copy of a profile (`cp deploy/profiles/2gb.env
deploy/profiles/custom.env`, then `make up PROFILE=custom`).

| Setting | Effect | When to change |
|---|---|---|
| `TEMPORA_MAILER_WORKERS` | Parallel deliveries from the queue to the API | Queue age grows during bursts and CPU is available |
| `TEMPORA_API_DB_READ_CONNS` | Concurrent read queries | Many CPUs; reads waiting (rare: only seen at polling overload) |
| `TEMPORA_SMTP_PROCESS_LIMIT` | Concurrent SMTP sessions (Postfix `default_process_limit`) | Many senders at once; each process costs memory |
| `TEMPORA_<SERVICE>_MEM_LIMIT` | Hard container memory limit | A container was OOM-killed (`docker inspect … OOMKilled`) |
| `TEMPORA_<SERVICE>_GOMEMLIMIT` | Soft target for the Go garbage collector | Keep about 75% of the memory limit, so the collector works harder before the kernel kills the process |
| `TEMPORA_RATE_*` | Abuse limits per client | Legitimate users behind one NAT hit them |

Keep each memory limit above the peak measured for its service in
[BENCHMARKS.md](BENCHMARKS.md#memory-and-cpu). The web container's peak
grows with open connections (245 MiB at 4,000 clients on 2gb), which is
why its limits were raised after Caddy was OOM-killed at the old 160 MiB.

## Frontend delivery

The app's first visit downloads about 140 KB: the main script (79 KB
brotli), CSS (11 KB gzip), and the Latin font subset (48 KB). Static files
are compressed at build time and served by Caddy as `.br` or `.gz` without
compressing per request. Hashed assets are cached for a year
(`immutable`); `index.html` is revalidated on each visit, so updates reach
visitors immediately. The admin console, QR code, docs and legal pages load
on demand.

## Scaling beyond one server

Tempora is designed for one server: the core database is SQLite with one
writer, live events are in process, and rate limits are per process.
Scale vertically first; the 4gb profile shows throughput grows with CPUs
(302 msg/s on 4 CPUs against 125 on 1). Splitting the mailer and Postfix
onto another host is possible because they reach the API only over HTTP,
but it is not packaged or tested. Running several API instances would need
a shared database (see [POSTGRESQL_MIGRATION.md](POSTGRESQL_MIGRATION.md),
not supported today) and shared rate limits and events.

## Measuring your own server

Run the same load test on a staging copy of your server (it starts its
own isolated stack and never touches a running deployment):

```sh
PROFILE=2gb sh tests/load/run.sh
```

It takes about 20 minutes and writes raw results under
`tests/load/results/`. Phases, options and how to read the output are in
[TESTING.md](TESTING.md#load-tests). Run it on a machine you can spare:
it saturates the CPUs on purpose.
