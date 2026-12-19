#!/bin/bash

publish_vision_frames() {
  local source_dir="$1" dest_dir="$2" phase
  mkdir -p "$dest_dir"
  shift 2
  for phase in "$@"; do
    [ -s "$source_dir/$phase.png" ] || { echo "Missing pairing framebuffer: $phase" >&2; return 1; }
    cp "$source_dir/$phase.png" "$dest_dir/$phase.png" || return 1
  done
}

vision_journey_case() (
  set -euo pipefail
  appearance="$1" journey="$2" suite="$3" method="$4" mock_flag="$5"
  shift 5
  mock_pid='' capture_pid='' device_id='' address=''
  evidence="$OUTPUT/$journey-$appearance"
  failure_dir="$DIAGNOSTICS/$journey-failure/$appearance"
  case_phases=("$@")
  mkdir "$evidence"
  started=$(date +%s)
  pairing_name="$SIM_NAME $journey $appearance"
  release_case() {
    local status=$?
    trap - EXIT
    set +e
    if [ -n "$capture_pid" ]; then
      kill "$capture_pid" 2>/dev/null || true
      wait "$capture_pid" || true
    fi
    if [ -n "$mock_pid" ]; then
      kill "$mock_pid" 2>/dev/null || true
      wait "$mock_pid" || true
    fi
    if [ "$status" -ne 0 ]; then
      python3 "$CI_ROOT/scripts/ci/vision_pairing_failure.py" "$evidence" "$failure_dir" \
        "$device_id" "$started" "$status" "${case_phases[@]}" || echo "Vision diagnostic collection incomplete" >&2
    fi
    cleanup_device "$device_id" "$pairing_name" 1
    exit "$status"
  }
  trap release_case EXIT
  ci_run "Create $appearance $journey simulator" 120 xcrun simctl create "$pairing_name" "$vision_device" "$vision_runtime" > "$evidence/device.log"
  device_id=$(simulator_udid "$evidence/device.log")
  ci_run "Boot $journey simulator" 120 xcrun simctl boot "$device_id"
  ci_run "Wait for $journey simulator" 600 xcrun simctl bootstatus "$device_id" -b
  python3 "$CI_ROOT/scripts/ci/vision_pairing_capture.py" "$device_id" "$evidence" "$@" > "$evidence/capture.log" 2>&1 &
  capture_pid=$!
  local pair_code="jp_vision_${journey}_$appearance"
  : > "$evidence/hub.log"
  env ${mock_flag:+"$mock_flag=1"} PORT=0 MOCK_PAIR_TOKEN="$pair_code" MOCK_PAIR_GRACE=2 \
    python3 -B -u "$SOURCE/scripts/mock/mock_hub.py" > "$evidence/hub.log" 2>&1 &
  mock_pid=$!
  for ((attempt=0; attempt<120; attempt++)); do
    kill -0 "$mock_pid" || return 1
    address=$(sed -nE 's/^mock hub on (127\.0\.0\.1:[0-9]+)$/http:\/\/\1/p' "$evidence/hub.log")
    kill -0 "$capture_pid" || return 1
    if [ -n "$address" ] && [ -s "$evidence/capture-port" ]; then break; fi
    sleep 0.5
  done
  [ -n "$address" ] && [ -s "$evidence/capture-port" ] || { echo 'vision fixtures did not publish their ports' >&2; return 1; }
  TEST_RUNNER_PERSONA_CAPTURE_PORT="$(cat "$evidence/capture-port")" \
    TEST_RUNNER_PERSONA_MOCK_HUB="$address" TEST_RUNNER_PERSONA_PAIR_CODE="$pair_code" \
    ci_run "Test $appearance $journey" 1200 "${journey_xcode[@]}" \
      -destination "id=$device_id" -parallel-testing-enabled NO \
      "-only-testing:PersonaVisionUITests/$suite/test${appearance}$method" \
      -resultBundlePath "$evidence/tests.xcresult" test-without-building
  ci_run "Verify $journey test executed" 120 python3 "$CI_ROOT/scripts/ci/apple_result.py" \
    "$evidence/tests.xcresult" "$suite"
  ci_run "Export $journey screenshots" 120 xcrun xcresulttool export attachments \
    --path "$evidence/tests.xcresult" --output-path "$evidence/attachments"
  publish_vision_frames "$evidence" "$DIAGNOSTICS/$journey/$appearance" "$@"
)

# Each checked-in case supplies a method suffix (testLight… / testDark…), one optional
# boolean mock flag, and literal capture phases. Only the journey name comes from the caller.
vision_journey() {
  local journey="$1" mock_flag="$4" appearance
  if [ -n "$mock_flag" ] && ! [[ "$mock_flag" =~ ^MOCK_[A-Z0-9_]+$ ]]; then
    echo "Invalid mock flag: $mock_flag" >&2; return 2
  fi
  local journey_xcode=("${XCODE[@]}" -scheme PersonaVision -derivedDataPath "$OUTPUT/vision"
    -disableAutomaticPackageResolution "${TEST_SIGNING[@]}")
  ci_run "Build Vision Pro $journey tests" 1200 "${journey_xcode[@]}" \
    -destination 'generic/platform=visionOS Simulator' ARCHS="$(uname -m)" ONLY_ACTIVE_ARCH=YES build-for-testing
  for appearance in Light Dark; do
    vision_journey_case "$appearance" "$@"
  done
}

vision_pairing() {
  case "${1:-${PERSONA_VISION_JOURNEY:-pairing}}" in
    pairing) vision_journey pairing PairingReconnectTests PairAndReconnect MOCK_RESTART \
               pairing paired restart-reconnected cold-reconnected ;;
    navigation) vision_journey navigation NavigationTests AssistantAndAgents '' \
                  assistant-main agents-list agent-chat assistant-returned ;;
    *) echo "Unknown vision journey" >&2; return 2 ;;
  esac
}
