---
name: persona-spacepro
description: Build and install the PICO Space Pro client, pair it to a Persona Hub over authorized ADB or in Settings, and verify an existing session.
---

# Persona on PICO Space Pro

Build the native Spatial Compose client from the repository root.

```bash
(cd android && ./gradlew :spacepro:testDebugUnitTest :spacepro:assembleDebug)
adb devices -l
adb -s <serial> install -r android/spacepro/build/outputs/apk/debug/spacepro-debug.apk
```

Use the serial of the selected headset. USB and wireless ADB use the same commands.

## Pair a development build

1. Run the local Persona Hub and open the installed Persona app.
2. Check the selected device and the local Hub. The dry run reports which reverse tunnels are needed.

   ```bash
   scripts/spacepro-auto-pair.sh --serial <serial> --dry-run
   ```

3. Run `scripts/spacepro-auto-pair.sh --serial <serial>` to create the missing loopback tunnels and send a short-lived pairing link into the debug app’s private cache. The helper reports whether the app accepted the request. Another app already using a required device port is reported as a conflict.
4. In the headset, open **Settings → Connection** to verify the Hub is connected, then **Agents** and open a session from a known computer. Reopen the app to check that the saved connection restores. A Hub health check and an ADB handoff alone cannot verify these steps.

## Pair in the app

For a release build or a Hub on another computer, open **Settings → Connection**. Use the Hub’s QR code, paste the pairing link in the app, or use its password sign-in. Replacing an existing Hub from a QR code or public link requires confirmation. Use HTTPS for non-loopback addresses.

Share pairing results only as connection status and the actions tested. Keep pairing links, device tokens, account information, and conversation contents out of shell arguments, logs, screenshots, and public reports.
