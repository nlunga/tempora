#!/bin/sh
# Load, throughput, recovery and capacity tests against a disposable
# Tempora stack (its own compose project, ports and volumes; deleted
# afterwards). Results go to tests/load/results/<timestamp>-<profile>/.
#
#   sh tests/load/run.sh                      2 GB profile on 2 CPUs, all phases
#   PROFILE=1gb sh tests/load/run.sh          1 GB profile, confined to 1 CPU
#   PHASES="I A B" sh tests/load/run.sh       selected phases (B, D, E need A)
#   KEEP_STACK=1 sh tests/load/run.sh         leave the stack running afterwards
#
# Phases, in run order: I idle memory, A SMTP throughput, L large messages,
# B mixed HTTP load, C queue growth with a mailer crash, E capacity ramp, S
# open live-update streams, D cleanup under load (last: it expires the
# mailboxes E and S use). After each phase the admin overview (database writer
# waits, size, request latency) is saved as overview-<phase>.json.
# Requires Docker and Go. k6 runs from the grafana/k6 image on CPUs the
# stack does not use.
set -eu

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
profile="${PROFILE:-2gb}"
case "$profile" in
  1gb) default_cpus=0 ;;
  2gb) default_cpus=0,1 ;;
  4gb) default_cpus=0-3 ;;
  *) echo "PROFILE must be 1gb, 2gb or 4gb" >&2; exit 2 ;;
esac
export E2E_PROFILE="$profile" E2E_CPUSET="${CPUS:-$default_cpus}"
k6_cpus="${K6_CPUS:-6-9}"
out="$here/results/$(date -u +%Y%m%dT%H%M%SZ)-$profile"
mkdir -p "$out"

export TEMPORA_E2E_PROJECT=tempora-load
export E2E_HTTP_PORT="${LOAD_HTTP_PORT:-8288}" E2E_HTTPS_PORT=8643 E2E_SMTP_PORT="${LOAD_SMTP_PORT:-2725}" E2E_PREVIEW_PORT=8289
# One machine generates all traffic, so the per-client limits are raised
# far above production values; the rate limiter is tested by the e2e suite.
export E2E_CREATE_PER_HOUR=10000 E2E_CREATE_BURST=1000 E2E_API_PER_MINUTE=100000
# Postfix's per-client connection limits (10 at once, 30 a minute) would
# otherwise cap the whole test at 30 messages a minute.
export E2E_SMTP_LIMIT_EXCEPTIONS="0.0.0.0/0 [::]/0"
export E2E_MAILBOX_LIFETIME="${LOAD_MAILBOX_LIFETIME:-10m}"
stack="$root/tests/e2e/stack.sh"
base="http://localhost:$E2E_HTTP_PORT"
k6base="http://host.docker.internal:$E2E_HTTP_PORT"
smtp="127.0.0.1:$E2E_SMTP_PORT"
smtpload="$out/smtpload"
phases="${PHASES:-I A L B C E S D}"   # B, D and E need the seed written by A
want() { case " $phases " in *" $1 "*) return 0 ;; *) return 1 ;; esac; }

log() { printf '\n== %s  %s\n' "$(date -u +%H:%M:%S)" "$*"; }

sample_stats() { # file
  echo "time,container,cpu_percent,mem_usage" > "$1"
  while :; do
    docker stats --no-stream --format '{{.Name}},{{.CPUPerc}},{{.MemUsage}}' |
      grep '^tempora-load-' | sed "s/^/$(date -u +%H:%M:%S),/" >> "$1"
    sleep 2
  done
}

sample_postfix() { # file: process count and their total RSS (KiB)
  echo "time,processes,rss_kib" > "$1"
  while :; do
    sh "$stack" exec postfix ps -o rss= 2>/dev/null |
      awk -v t="$(date -u +%H:%M:%S)" '{n++; s+=$1} END {if (n) printf "%s,%d,%d\n", t, n, s}' >> "$1"
    sleep 1
  done
}

sample_queue() { # file
  echo "time,queued,processing,retry,delivered" > "$1"
  while :; do
    s="$(sh "$stack" exec mailer tempora-mailer queue stats 2>/dev/null || true)"
    if [ -n "$s" ]; then
      printf '%s,%s,%s,%s,%s\n' "$(date -u +%H:%M:%S)" \
        "$(echo "$s" | awk '$1=="queued"{print $2}')" "$(echo "$s" | awk '$1=="processing"{print $2}')" \
        "$(echo "$s" | awk '$1=="retry"{print $2}')" "$(echo "$s" | awk '$1=="delivered"{print $2}')" >> "$1"
    fi
    sleep 1
  done
}

bg_pids=""
stop_samplers() { for p in $bg_pids; do kill "$p" 2>/dev/null || true; done; bg_pids=""; }
cleanup() {
  stop_samplers
  sh "$stack" logs web api mailer postfix > "$out/stack.log" 2>&1 || true
  # Restarts or OOM kills during the run would distort every figure.
  for c in $(sh "$stack" compose ps -aq 2>/dev/null); do
    docker inspect -f '{{.Name}} restarts={{.RestartCount}} oom_killed={{.State.OOMKilled}} status={{.State.Status}}' "$c"
  done > "$out/containers.txt" 2>&1 || true
  if [ -z "${KEEP_STACK:-}" ]; then sh "$stack" down >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT

log "building smtpload"
(cd "$root" && go build -o "$smtpload" ./tests/load/smtpload)
# ssehold runs inside the Docker network (see phase S).
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH="$(docker version -f '{{.Server.Arch}}')" \
  go build -o "$out/ssehold" ./tests/load/ssehold)

log "starting the load stack"
sh "$stack" up > "$out/stack-up.log" 2>&1
docker compose -p tempora-load images --format json 2>/dev/null > "$out/images.json" || true
{ uname -a; docker info --format 'Docker {{.ServerVersion}}, {{.NCPU}} CPUs, {{.MemTotal}} bytes memory'
  echo "profile $profile, stack confined to CPUs $E2E_CPUSET, k6 on CPUs $k6_cpus"; } > "$out/environment.txt"

# An administrator for reading the overview (throwaway stack and password).
admin_pass="$(head -c 18 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24)"
printf '%s\n' "$admin_pass" | sh "$stack" exec api tempora-api admin users add loadadmin --role=viewer --password-stdin >/dev/null
jar="$out/.admin-cookies"
curl -sf -c "$jar" -H 'X-Tempora-Request: 1' -H 'Content-Type: application/json' \
  -d "{\"username\":\"loadadmin\",\"password\":\"$admin_pass\"}" "$base/api/v1/admin/session" >/dev/null
overview() { curl -sf -b "$jar" "$base/api/v1/admin/overview" > "$out/overview-$1.json" || true; }

k6() { # summary-name, then -e options
  name="$1"; shift
  docker run --rm --cpuset-cpus "$k6_cpus" -v "$here:/scripts:ro" -v "$out:/out" \
    -e BASE_URL="$k6base" -e SEED=/out/seed.json -e SUMMARY="/out/$name.json" "$@" \
    grafana/k6:1.5.0 run --quiet /scripts/http.js > "$out/$name.txt" 2>&1
}

if want I; then
log "I: idle memory (60 s after start, no traffic)"
sleep 60
docker stats --no-stream --format '{{.Name}},{{.CPUPerc}},{{.MemUsage}}' | grep '^tempora-load-' > "$out/idle.csv"
cat "$out/idle.csv"
fi

a_started=$(date +%s)
if want A; then
log "A: SMTP throughput (1000 messages with 16 KiB attachments, 20 concurrent senders)"
sample_stats "$out/stats-smtp.csv" & bg_pids="$bg_pids $!"
sample_queue "$out/queue-smtp.csv" & bg_pids="$bg_pids $!"
sample_postfix "$out/postfix-smtp.csv" & bg_pids="$bg_pids $!"
"$smtpload" -http "$base" -smtp "$smtp" -mailboxes 50 -messages 1000 -concurrency 20 \
  -attachment-bytes 16384 -seed "$out/seed.json" > "$out/smtp-throughput.json"
stop_samplers
cat "$out/smtp-throughput.json"
overview A

fi
if want L; then
log "L: large messages (40 messages with 6 MiB attachments, 8.2 MiB encoded, 10 concurrent senders)"
sample_stats "$out/stats-large.csv" & bg_pids="$bg_pids $!"
"$smtpload" -http "$base" -smtp "$smtp" -mailboxes 10 -messages 40 -concurrency 10 \
  -attachment-bytes 6291456 > "$out/large-messages.json" || echo "large message run reported a failure"
stop_samplers
cat "$out/large-messages.json"
overview L
fi
if want B; then
log "B: HTTP load (visitors, address creation, inbox refreshes, message and attachment reads; 2 minutes)"
sample_stats "$out/stats-http.csv" & bg_pids="$bg_pids $!"
k6 k6-http -e DURATION=2m || echo "k6 thresholds not met (see k6-http.txt)"
stop_samplers
tail -40 "$out/k6-http.txt"
overview B

fi
if want C; then
log "C: queue growth and crash recovery (600 messages, 30 senders, mailer killed half way)"
sample_stats "$out/stats-recovery.csv" & bg_pids="$bg_pids $!"
sample_queue "$out/queue-recovery.csv" & bg_pids="$bg_pids $!"
sample_postfix "$out/postfix-recovery.csv" & bg_pids="$bg_pids $!"
"$smtpload" -http "$base" -smtp "$smtp" -mailboxes 10 -messages 600 -concurrency 30 -attachment-bytes 0 \
  -during "sh '$stack' compose kill -s SIGKILL mailer && sh '$stack' compose start mailer" \
  -timeout 20m > "$out/queue-recovery.json" || echo "queue recovery run reported a failure"
stop_samplers
cat "$out/queue-recovery.json"
overview C

fi
if want E; then
log "E: capacity ramp (open inboxes refreshing every 2 s; 45 s per level)"
# Stops at the first level where p95 exceeds 500 ms or more than 1 % of
# requests fail (k6 exits non-zero when a threshold is crossed).
for vus in ${CAPACITY_LEVELS:-100 250 500 1000 2000 4000}; do
  sample_stats "$out/stats-capacity-$vus.csv" & bg_pids="$bg_pids $!"
  if k6 "capacity-$vus" -e SCENARIOS=inbox -e INBOX_VUS="$vus" -e DURATION=45s; then res=pass; else res=fail; fi
  stop_samplers
  echo "$vus inboxes: $res"
  echo "$vus,$res" >> "$out/capacity.csv"
  overview "E-$vus"
  [ "$res" = fail ] && break
done
fi
if want S; then
log "S: open live-update streams (held 60 s per level, from inside the Docker network)"
# Browsers keep one stream per tab; the API caps streams at 2,000 per
# process and 6 per client address, so the last default level is refused
# in part by design.
for n in ${STREAM_LEVELS:-500 1000 2000 2100}; do
  sample_stats "$out/stats-streams-$n.csv" & bg_pids="$bg_pids $!"
  docker run --rm --network "${TEMPORA_E2E_PROJECT}_app" --cpuset-cpus "$k6_cpus" \
    -v "$out:/run:ro" alpine:3.22 /run/ssehold -url http://api:8080 -seed /run/seed.json \
    -streams "$n" -hold 60s > "$out/streams-$n.json" || echo "stream run reported a failure"
  stop_samplers
  cat "$out/streams-$n.json"
  overview "S-$n"
done

fi
if want D; then
log "D: cleanup under load (mailboxes from A and B expire; light traffic continues)"
# Run traffic until phase A's and B's mailboxes have expired and the
# retention worker (1-minute interval) has swept them: lifetime after phase
# A started, plus phase B's 2 minutes, plus 3 minutes of margin.
lifetime_secs=$(echo "$E2E_MAILBOX_LIFETIME" | awk '/m$/{print $0*60} /h$/{print $0*3600} /s$/{print $0+0}')
cleanup_secs=$(( a_started + lifetime_secs + 300 - $(date +%s) ))
[ "$cleanup_secs" -lt 60 ] && cleanup_secs=60
sample_stats "$out/stats-cleanup.csv" & bg_pids="$bg_pids $!"
k6 k6-cleanup -e DURATION="${cleanup_secs}s" -e SCENARIOS=visitors,create -e VISITOR_RATE=10 -e CREATE_RATE=2 ||
  echo "k6 thresholds not met (see k6-cleanup.txt)"
stop_samplers
sh "$stack" logs api 2>/dev/null | grep '"retention sweep' > "$out/retention-sweeps.log" || true
cat "$out/retention-sweeps.log"
overview D

fi
sh "$stack" exec mailer tempora-mailer queue stats > "$out/queue-final.txt" 2>&1 || true
docker system df -v 2>/dev/null | grep 'tempora-load' > "$out/volumes.txt" || true
log "results in $out"
