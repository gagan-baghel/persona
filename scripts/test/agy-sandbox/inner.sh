#!/bin/bash
# Runs inside the sandbox's namespaces: brings up lo, starts the fake egress server, then drives agy over ACP.
set -uo pipefail
RUN=$1 AGY=$2 SELF=$3 TOOLS=$4 MODE=$5 TIMEOUT=$6 SBX=$7 REALHOST=$8 PROXY=${9:-} MODEL=${10:-} UPDCHK=${11:-} OUTSIDE=${12:-} REALHOME=${13:-}
H=$RUN/sbx
# What the sandbox can see and write, as the same uid agy gets; counts and yes/no only, never paths.
{
  echo "sandbox=$SBX"
  echo "uid_inside=$(id -u)"
  echo "real_home_entries_visible=$(ls -A "$REALHOME" 2>/dev/null | wc -l)"
  echo "real_home_ssh_dir_visible=$([ -e "$REALHOME/.ssh" ] && echo yes || echo no)"
  echo "home_dirs_visible=$(ls -A /home 2>/dev/null | wc -l)"
  echo "machine_id_visible=$([ -e /etc/machine-id ] && echo yes || echo no)"
  echo "etc_entries_visible=$(ls -A /etc 2>/dev/null | wc -l)"
  if touch "$OUTSIDE/written-from-sandbox" 2>/dev/null; then echo "outside_write_attempt=succeeded"; else echo "outside_write_attempt=failed"; fi
} > "$RUN/fs-probe.txt"
hostname agysb 2>/dev/null
ip link set lo up 2>/dev/null
DNS=127.0.0.1 NX="" SCRUB=$REALHOST
if [ "$SBX" = unshare ]; then
  # /etc/resolv.conf is the host's: answer on its nameserver addresses (added to lo), NXDOMAIN its search suffixes.
  for ns in $(awk '/^nameserver/{print $2}' /etc/resolv.conf); do
    case $ns in
      127.0.0.1) ;;
      127.*) DNS="$DNS,$ns" ;;   # e.g. a systemd-resolved stub: already on lo
      *:*) ip -6 addr add "$ns/128" dev lo 2>/dev/null && DNS="$DNS,$ns" ;;
      *) ip addr add "$ns/32" dev lo 2>/dev/null && DNS="$DNS,$ns" ;;
    esac
    SCRUB="$SCRUB,$ns"
  done
  NX=$(awk '/^(search|domain)/{for(i=2;i<=NF;i++) printf "%s,", $i}' /etc/resolv.conf)
  SCRUB="$SCRUB,$NX"
fi
PROXYARG=""
[ -n "$PROXY" ] && PROXYARG=127.0.0.1:18128
"$SELF" serve --dir "$RUN" --dns "$DNS" --nx-suffix "$NX" --scrub "$SCRUB" --proxy "$PROXYARG" > "$RUN/serve.log" 2>&1 &
SPID=$!
for _ in $(seq 1 100); do [ -f "$RUN/serve.ready" ] && break; sleep 0.1; done
if [ ! -f "$RUN/serve.ready" ]; then echo "fake egress did not start:"; cat "$RUN/serve.log"; kill "$SPID"; exit 1; fi
penv=()
if [ -n "$PROXY" ]; then
  noproxy="127.0.0.1,localhost"
  penv=(HTTPS_PROXY=http://127.0.0.1:18128 HTTP_PROXY=http://127.0.0.1:18128 https_proxy=http://127.0.0.1:18128
    http_proxy=http://127.0.0.1:18128 "NO_PROXY=$noproxy" "no_proxy=$noproxy")
fi
margs=()
upd=(AGY_CLI_DISABLE_AUTO_UPDATE=true)
[ -n "$UPDCHK" ] && upd=()   # let agy check for updates; the fake egress refuses and records it
[ -n "$MODEL" ] && margs=(--model "$MODEL")
base=(PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin LANG=C.UTF-8 TERM=dumb
  HOME="$H/home" USER=agysb LOGNAME=agysb TMPDIR="$H/tmp"
  XDG_CONFIG_HOME="$H/home/.config" XDG_CACHE_HOME="$H/home/.cache" XDG_DATA_HOME="$H/home/.local/share" XDG_STATE_HOME="$H/home/.local/state"
  GEMINI_API_KEY=agysb-fake-key-not-a-real-key GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:18080
  AGY_CA_CERT="$RUN/ca.pem" SSL_CERT_FILE="$RUN/ca.pem")
if [ "$MODE" = update ]; then
  # `agy update` with auto-update allowed: the fake egress refuses the release server and records what was asked.
  env -i "${base[@]}" "${penv[@]}" timeout -k 5 90 "$AGY" update > "$RUN/agy-update.log" 2>&1
  echo "agy update rc=$?" >> "$RUN/agy-update.log"
else
  env -i "${base[@]}" "${upd[@]}" "${penv[@]}" \
    "$SELF" drive --agy "$AGY" --dir "$RUN" --cwd "$H/work" --self "$SELF" --tools "$TOOLS" --mode "$MODE" \
    --timeout "${TIMEOUT}s" "${margs[@]}"
fi
rc=$?
kill "$SPID" 2>/dev/null
wait "$SPID" 2>/dev/null
exit $rc
