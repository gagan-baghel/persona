#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: sign-release-hap.sh --input <unsigned.hap> --output <signed.hap> [--sign-alg SHA256withECDSA] [--dry-run]

Required environment variables (external only, never hardcoded):
  HARMONY_KEYSTORE_PATH   Path to release .p12/.jks keystore file
  HARMONY_KEYSTORE_PASS   Keystore password
  HARMONY_KEY_ALIAS       Signing key alias inside the keystore
  HARMONY_KEY_PASS        Signing key password
  HARMONY_CERT_PATH       Path to release .cer certificate file
  HARMONY_PROFILE_PATH    Path to release .p7b provisioning profile file
  HARMONY_HAP_SIGN_TOOL   Path to hap-sign-tool.jar (or set DEVECO_SDK_HOME)
EOF
}

INPUT_HAP=""
OUTPUT_HAP=""
SIGN_ALG="${HARMONY_SIGN_ALG:-SHA256withECDSA}"
DRY_RUN=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --input)
      [ "$#" -ge 2 ] || { echo "error: --input requires a path" >&2; exit 2; }
      INPUT_HAP="$2"
      shift 2
      ;;
    --output)
      [ "$#" -ge 2 ] || { echo "error: --output requires a path" >&2; exit 2; }
      OUTPUT_HAP="$2"
      shift 2
      ;;
    --sign-alg)
      [ "$#" -ge 2 ] || { echo "error: --sign-alg requires a value" >&2; exit 2; }
      SIGN_ALG="$2"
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
      echo "error: unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

HAP_SIGN_TOOL="${HARMONY_HAP_SIGN_TOOL:-}"
if [ -z "$HAP_SIGN_TOOL" ] && [ -n "${DEVECO_SDK_HOME:-}" ]; then
  CANDIDATE_TOOL="${DEVECO_SDK_HOME%/}/default/openharmony/toolchains/lib/hap-sign-tool.jar"
  if [ -f "$CANDIDATE_TOOL" ]; then
    HAP_SIGN_TOOL="$CANDIDATE_TOOL"
  fi
fi

missing=()
[ -n "${HARMONY_KEYSTORE_PATH:-}" ] || missing+=("HARMONY_KEYSTORE_PATH")
[ -n "${HARMONY_KEYSTORE_PASS:-}" ] || missing+=("HARMONY_KEYSTORE_PASS")
[ -n "${HARMONY_KEY_ALIAS:-}" ] || missing+=("HARMONY_KEY_ALIAS")
[ -n "${HARMONY_KEY_PASS:-}" ] || missing+=("HARMONY_KEY_PASS")
[ -n "${HARMONY_CERT_PATH:-}" ] || missing+=("HARMONY_CERT_PATH")
[ -n "${HARMONY_PROFILE_PATH:-}" ] || missing+=("HARMONY_PROFILE_PATH")
[ -n "$HAP_SIGN_TOOL" ] || missing+=("HARMONY_HAP_SIGN_TOOL")
[ -n "$INPUT_HAP" ] || missing+=("--input")
[ -n "$OUTPUT_HAP" ] || missing+=("--output")

if [ "${#missing[@]}" -gt 0 ]; then
  echo "error: missing required signing parameters: ${missing[*]}" >&2
  exit 2
fi

case "$SIGN_ALG" in
  SHA256withECDSA|SHA384withECDSA|SHA256withRSA|SHA384withRSA) ;;
  *)
    echo "error: unsupported --sign-alg: $SIGN_ALG" >&2
    exit 2
    ;;
esac

require_file() {
  local label="$1"
  local file_path="$2"
  if [ ! -f "$file_path" ] || [ ! -r "$file_path" ]; then
    echo "error: required $label file not found or unreadable: $file_path" >&2
    exit 1
  fi
}

require_file "HARMONY_KEYSTORE_PATH" "$HARMONY_KEYSTORE_PATH"
require_file "HARMONY_CERT_PATH" "$HARMONY_CERT_PATH"
require_file "HARMONY_PROFILE_PATH" "$HARMONY_PROFILE_PATH"
require_file "HARMONY_HAP_SIGN_TOOL" "$HAP_SIGN_TOOL"
require_file "--input" "$INPUT_HAP"

JAVA_BIN="java"
if [ -n "${JAVA_HOME:-}" ] && [ -x "${JAVA_HOME%/}/bin/java" ]; then
  JAVA_BIN="${JAVA_HOME%/}/bin/java"
fi

REDACTED_CMD=(
  "$JAVA_BIN" -jar "$HAP_SIGN_TOOL" sign-app
  -mode localSign
  -keyAlias "$HARMONY_KEY_ALIAS"
  -keyPwd "***"
  -appCertFile "$HARMONY_CERT_PATH"
  -profileFile "$HARMONY_PROFILE_PATH"
  -inFile "$INPUT_HAP"
  -signAlg "$SIGN_ALG"
  -keystoreFile "$HARMONY_KEYSTORE_PATH"
  -keystorePwd "***"
  -outFile "$OUTPUT_HAP"
  -signCode "1"
)

if [ "$DRY_RUN" -eq 1 ]; then
  printf 'DRY_RUN:'
  for arg in "${REDACTED_CMD[@]}"; do
    if [ "$arg" = "***" ]; then
      printf ' ***'
    else
      printf ' %q' "$arg"
    fi
  done
  printf '\n'
  exit 0
fi

if ! command -v "$JAVA_BIN" >/dev/null 2>&1 && [ ! -x "$JAVA_BIN" ]; then
  echo "error: java binary not found ($JAVA_BIN)" >&2
  exit 1
fi

mkdir -p "$(dirname "$OUTPUT_HAP")"

"$JAVA_BIN" -jar "$HAP_SIGN_TOOL" sign-app \
  -mode localSign \
  -keyAlias "$HARMONY_KEY_ALIAS" \
  -keyPwd "$HARMONY_KEY_PASS" \
  -appCertFile "$HARMONY_CERT_PATH" \
  -profileFile "$HARMONY_PROFILE_PATH" \
  -inFile "$INPUT_HAP" \
  -signAlg "$SIGN_ALG" \
  -keystoreFile "$HARMONY_KEYSTORE_PATH" \
  -keystorePwd "$HARMONY_KEYSTORE_PASS" \
  -outFile "$OUTPUT_HAP" \
  -signCode "1"

if [ ! -s "$OUTPUT_HAP" ]; then
  echo "error: signed output HAP was not produced: $OUTPUT_HAP" >&2
  exit 1
fi

echo "Signed release HAP: $OUTPUT_HAP"
