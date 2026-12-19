#!/usr/bin/env bash
# Pair a debug Space Pro APK to the local Persona Hub over an authorized ADB connection.

set -euo pipefail

APP_ID="${PERSONA_SPACEPRO_APP_ID:-com.example.persona.spacepro}"
ACTIVITY_CLASS="persona.spacepro.platform.LaunchActivity"
HTTP_PORT="${PERSONA_HUB_HTTP_PORT:-18660}"
TLS_PORT="${PERSONA_HUB_TLS_PORT:-18662}"
ADB_SERIAL="${ADB_SERIAL:-}"
HUB_BIN="${PERSONA_HUB_BIN:-}"
DRY_RUN=0

usage() {
  cat <<'EOF'
Usage: scripts/spacepro-auto-pair.sh [options]

Options:
  --serial <id>       ADB device serial (required if more than one device is online)
  --app-id <pkg>      Android applicationId (default: com.example.persona.spacepro)
  --http-port <port>  Local Persona Hub HTTP port (default: 18660)
  --tls-port <port>   Local Persona Hub TLS port (default: 18662)
  --hub-bin <path>    Path to persona-hub binary (default: ~/.persona/bin/persona-hub or PATH)
  --dry-run           Check the Hub, selected app and required tunnels without changing them
  -h, --help          Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --serial)
      ADB_SERIAL="${2:-}"
      shift 2
      ;;
    --app-id)
      APP_ID="${2:-}"
      shift 2
      ;;
    --http-port)
      HTTP_PORT="${2:-}"
      shift 2
      ;;
    --tls-port)
      TLS_PORT="${2:-}"
      shift 2
      ;;
    --hub-bin)
      HUB_BIN="${2:-}"
      shift 2
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "error: unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if ! [[ "$APP_ID" =~ ^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$ ]]; then
  echo "error: invalid Android application ID" >&2
  exit 2
fi
for port in "$HTTP_PORT" "$TLS_PORT"; do
  if ! [[ "$port" =~ ^[1-9][0-9]{0,4}$ ]] || (( port > 65535 )); then
    echo "error: invalid port: $port" >&2
    exit 2
  fi
done

if ! command -v adb >/dev/null 2>&1; then
  echo "error: adb not found in PATH" >&2
  exit 1
fi
if ! command -v python3 >/dev/null 2>&1; then
  echo "error: python3 not found in PATH" >&2
  exit 1
fi

if [[ -z "$HUB_BIN" ]]; then
  if [[ -x "${HOME}/.persona/bin/persona-hub" ]]; then
    HUB_BIN="${HOME}/.persona/bin/persona-hub"
  elif command -v persona-hub >/dev/null 2>&1; then
    HUB_BIN="$(command -v persona-hub)"
  fi
fi

if [[ -z "$HUB_BIN" || ! -x "$HUB_BIN" ]]; then
  echo "error: persona-hub binary not found (checked ~/.persona/bin/persona-hub and PATH)" >&2
  exit 1
fi

resolve_adb_serial() {
  if [[ -n "$ADB_SERIAL" ]]; then
    if [[ "$(adb -s "$ADB_SERIAL" get-state 2>/dev/null)" != device ]]; then
      echo "error: selected ADB device is not online" >&2
      return 1
    fi
    printf '%s\n' "$ADB_SERIAL"
    return
  fi
  local devices
  devices="$(adb devices | awk 'NR>1 && $2=="device" {print $1}')"
  case "$(printf '%s\n' "$devices" | awk 'NF {n++} END {print n+0}')" in
    1) printf '%s\n' "$devices" ;;
    0) echo "error: connect a headset with USB or wireless ADB" >&2; return 1 ;;
    *) echo "error: multiple ADB devices online; select the headset with --serial" >&2; return 1 ;;
  esac
}

TARGET_SERIAL="$(resolve_adb_serial)"
if ! curl --noproxy '*' -fsS --max-time 3 "http://127.0.0.1:${HTTP_PORT}/api/v1/health" >/dev/null 2>&1; then
  echo "error: local Persona Hub is not responding on the selected HTTP port" >&2
  exit 1
fi

if ! adb -s "$TARGET_SERIAL" shell run-as "$APP_ID" true >/dev/null 2>&1; then
  echo "error: private ADB pairing requires the installed debug APK; open Settings > Connection on the headset for QR or password pairing" >&2
  exit 1
fi

# Keep an existing reverse untouched; never replace a mapping owned by another service.
reverse_list="$(adb -s "$TARGET_SERIAL" reverse --list)"
for port in "$HTTP_PORT" "$TLS_PORT"; do
  target="$(printf '%s\n' "$reverse_list" | awk -v source="tcp:$port" 'NF >= 2 && $(NF-1) == source {print $NF; exit}')"
  if [[ "$target" == "tcp:$port" ]]; then
    continue
  fi
  if [[ -n "$target" ]]; then
    echo "error: headset port $port already maps to a different target" >&2
    exit 1
  fi
  if (( DRY_RUN )); then
    echo "[spacepro-auto-pair] would forward headset port $port to the local Hub"
  else
    adb -s "$TARGET_SERIAL" reverse --no-rebind "tcp:$port" "tcp:$port" >/dev/null
  fi
done

if (( DRY_RUN )); then
  echo "[spacepro-auto-pair] Hub and debug app reachable; no pairing code generated"
  exit 0
fi

python3 - "$HUB_BIN" "$TARGET_SERIAL" "$APP_ID" "$ACTIVITY_CLASS" "$HTTP_PORT" "$TLS_PORT" <<'PY'
import re
import secrets
import shlex
import subprocess
import sys
import time
import urllib.parse

hub_bin, serial, app_id, activity_class, http_port, tls_port = sys.argv[1:]
request_id = secrets.token_hex(16)
pending = f"cache/spacepro-pair-{request_id}"
accepted = f"{pending}.accepted"


def adb_shell(*args, data=None, timeout=8):
    return subprocess.run(
        ["adb", "-s", serial, "shell", "-T", shlex.join(args)],
        input=data, capture_output=True, timeout=timeout, check=False,
    )


def private(*args, data=None):
    return adb_shell("run-as", app_id, *args, data=data)


def local_pairing_uri():
    issued = subprocess.run(
        [hub_bin, "pair", "--android"], capture_output=True, timeout=20, check=False,
    )
    if issued.returncode:
        raise SystemExit("error: the Hub could not issue an Android pairing code")
    match = re.search(rb"persona://pair\?[^\s\"'<>]+", issued.stdout)
    if not match:
        raise SystemExit("error: the Hub did not return an Android pairing link")
    values = urllib.parse.parse_qs(urllib.parse.urlsplit(match[0].decode("ascii")).query)
    token = values.get("token", [""])[0]
    if not token:
        raise SystemExit("error: missing pairing code in the Hub response")
    params = {"url": f"http://127.0.0.1:{http_port}", "token": token}
    if values.get("hub"):
        params["hub"] = values["hub"][0]
    if values.get("fp"):
        params.update(fp=values["fp"][0], tls=tls_port)
    link = "persona://pair?" + urllib.parse.urlencode(params)
    if len(link) > 16384:
        raise SystemExit("error: pairing link exceeds the app's limit")
    return link.encode("ascii")


try:
    link = local_pairing_uri()
    try:
        # The only payload sent through adb is stdin to a shell running as the app.
        if private("sh", "-c", f"umask 077 && mkdir -p cache && cat > {pending}", data=link).returncode:
            raise SystemExit("error: could not stage the pairing code in the app's private cache")
        launch = adb_shell(
            "am", "start", "-W", "-n", f"{app_id}/{activity_class}",
            "-a", "persona.spacepro.action.IMPORT_PAIRING",
            "--es", "persona.spacepro.EXTRA_PAIR_REQUEST", request_id,
            timeout=25,
        )
        if launch.returncode or b"Error:" in launch.stdout or b"Exception" in launch.stderr:
            raise SystemExit("error: could not open the headset pairing activity")
        for _ in range(20):
            if private("test", "-f", accepted).returncode == 0:
                break
            time.sleep(0.25)
        else:
            raise SystemExit("error: the app did not accept the handoff; update the debug APK or use Settings > Connection")
    finally:
        if private("rm", "-f", pending, accepted).returncode:
            raise SystemExit("error: could not confirm private handoff cleanup on the selected device")
except (OSError, ValueError, subprocess.TimeoutExpired):
    raise SystemExit("error: pairing could not finish; check the selected device and Hub")

print("[spacepro-auto-pair] app received the request; verify the connected Hub in Settings > Connection")
PY
