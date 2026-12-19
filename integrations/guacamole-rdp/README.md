# Guacamole Remote Desktop for Persona

For people who want to open an existing RDP desktop from a computer's page in Persona Web. The extension uses Apache Guacamole to show the desktop. The browser signs in with its existing Persona device credential. The extension keeps the RDP credentials server-side.

The browser and Persona API share an HTTPS origin. Persona routes the desktop stream to a private Guacamole web application, which uses `guacd` to connect to the configured RDP server. The extension appears on configured computers when they are online. The viewer opens in view-only mode until you select **Take control**. It can coexist with Persona's VNC screen-sharing module.

## Requirements

- A Persona Hub supporting the extension's manifest, reached through the Persona Web app over HTTPS.
- Apache Guacamole and `guacd` 1.6.0. The example uses Docker Compose on the Hub host.
- An existing RDP server for each computer you want to expose. Its address must be reachable from `guacd`, and its port need not be published on the Internet.
- A full Persona device sign-in in the browser. Share links, pairing codes and scoped device credentials cannot open the desktop.

## Deploy the private gateway

The [Compose example](deploy/compose.yaml) uses the official Guacamole images and their [encrypted JSON authentication extension](https://guacamole.apache.org/doc/1.6.0/gug/json-auth.html). It publishes the web application on the Hub host's loopback address and keeps `guacd` inside Docker networking. This setup needs no Guacamole database or separately administered Guacamole logins.

On the Hub host, use a private directory outside the checkout. Create the shared 16-byte key once and keep it when restarting the service.

```sh
install -d -m 0700 "$HOME/.config/persona-guacamole"
export GUACAMOLE_JSON_KEY_FILE="$HOME/.config/persona-guacamole/json-key"
if [ ! -f "$GUACAMOLE_JSON_KEY_FILE" ]; then
    ( umask 077; set -Ce
      json_key=$(openssl rand -hex 16)
      printf '%s' "$json_key" > "$GUACAMOLE_JSON_KEY_FILE"
      chmod 0444 "$GUACAMOLE_JSON_KEY_FILE" )
fi
docker compose -f integrations/guacamole-rdp/deploy/compose.yaml up -d
```

Use a 32-digit hexadecimal key with no trailing newline. The Compose file mounts it read-only and the image's unprivileged user must be able to read it. For a local Compose file secret, mode `0444` under the private `0700` directory meets both requirements. If your deployment has its own secrets store, give just the Guacamole process access to the mounted key instead. Use the same key in Persona's private extension config below.

The example gateway is available to the Hub at `http://127.0.0.1:18080/guacamole/`. Set `GUACAMOLE_PORT` before starting Compose if that port is in use. If the Hub runs in a container, use an arrangement where its host-access proxy can reach the private gateway, or an extension-approved HTTPS gateway. The two containers must share a network. Only `guacd` needs a route to the RDP machines, and private endpoints must be reachable from that container. If the RDP server also runs on the Docker host, configure a private route or a firewall rule limited to the gateway. A `localhost` RDP address inside `guacd` refers to that container.

Each computer supplies an RDP TLS certificate fingerprint. Obtain the certificate from the server or its administrator before configuring Persona. Guacamole passes the fingerprint to FreeRDP. A matching fingerprint allows a dedicated self-signed certificate, and FreeRDP can also accept certificates that pass its usual hostname and trust-store checks. For a local certificate file, this command prints its SHA-256 fingerprint as 64 hex digits.

```sh
openssl x509 -in /path/to/rdp-server.crt -outform DER | openssl dgst -sha256 -binary | xxd -p -c 64
```

## Serve the viewer on Persona's origin

From the repository root, install the viewer with Python 3 into a directory readable by the HTTPS web server. The online path uses curl. The installer fetches Apache Guacamole Common JS 1.6.0 from Maven Central, verifies the release ZIP against its pinned SHA-256 and installs `all.min.js` as `vendor/guacamole.min.js`.

```sh
python3 integrations/guacamole-rdp/deploy/install-viewer.py /srv/persona/rdp-viewer
```

For an offline installation, put the same [release ZIP](https://repo.maven.apache.org/maven2/org/apache/guacamole/guacamole-common-js/1.6.0/guacamole-common-js-1.6.0.zip) on the machine and pass `--archive /path/to/guacamole-common-js-1.6.0.zip`. The checksum check remains in effect. The Compose images can likewise be loaded from trusted image archives, then started with `up -d --pull never`.

Adapt [the Nginx snippet](deploy/nginx.conf) inside Persona's existing HTTPS server. Set your public Persona origin in the viewer's Content Security Policy and use the actual Hub upstream. The viewer lives at `/api/rdp-viewer/`, which the Persona service worker passes through to the server. If Persona is installed under a URL prefix, use the same prefix in the static route, the browser-facing tunnel route and `viewer_url`. Pass the tunnel to the extension route using the same prefix rewrite as other Hub API requests.

The tunnel requires HTTP/1.1 WebSocket upgrade, including its subprotocol. It uses the standard browser WebSocket API, so its URL carries the device token and a short-lived launch grant. Keep the tunnel query out of reverse proxy, CDN and tracing logs. The snippet excludes the exact tunnel route from request logging. Leave the launch endpoint on the normal authenticated Hub API and keep Guacamole's own web application private.

Test and reload Nginx with `nginx -t` and your system's normal Nginx reload command.

## Install and configure the extension

From a Persona source checkout, build the package for the Hub host. Change `linux-amd64` to the Hub host's platform if necessary.

```sh
personad extension pack "$PWD/integrations/guacamole-rdp" \
    --platforms linux-amd64 --out /path/to/artifacts
```

On the running Hub, use the same `PERSONA_HOME` as the Hub service. Install the package using its absolute path and approve the permissions shown.

```sh
personad extension install /path/to/artifacts/guacamole-rdp-0.1.0.tar.gz
personad extension show guacamole-rdp
```

Under the extension's reported `data_dir`, create `config.json` owned by the Hub service user with mode `0600`. Enter the values using a private file editor. Keys under `targets` are Persona computer IDs, such as the ID in a computer detail URL.

```json
{
  "viewer_url": "https://persona.example.com/api/rdp-viewer/",
  "guacamole_url": "http://host.persona.internal:18080/guacamole/",
  "json_secret_key": "<32 hex digits>",
  "targets": {
    "lab-computer": {
      "hostname": "desktop.example.com",
      "port": 3389,
      "username": "desktop-user",
      "password": "<RDP password>",
      "cert_fingerprint": "<64 hex digits>"
    }
  }
}
```

- `viewer_url` must match the HTTPS origin of the Persona Web app and must end with `/api/rdp-viewer/`.
- `guacamole_url` points to the Guacamole web application's context root. For the default extension sandbox, use `host.persona.internal` to route to a gateway on the Hub's loopback. If using a separate HTTPS host, allow its destination in the extension's **Network and isolation** settings. Keep the HTTPS certificate trusted by the extension.
- `json_secret_key` matches the file mounted into Guacamole. Keep it out of URLs, command arguments and logs.
- Each target contains the address reachable by `guacd`, the RDP account credentials and the server certificate fingerprint. Add `domain` for an account that needs it. Use a dedicated account with access appropriate to the desktop's tasks.

After creating or modifying `config.json`, use **Restart** in the extension's details in the Hub admin console. Alternatively disable and re-enable the extension to reload its configuration. Secret or certificate rotation requires changing the affected configuration, then restarting the extension. A new Guacamole JSON key also requires recreating the Guacamole container with that key.

## Verify the full connection

1. In a signed-in Persona Web tab, open **Computers**, select the computer configured in `targets`, and select **Open remote desktop** under **Remote Desktop**. Confirm a real desktop frame arrives.
2. Select **Take control**, open a text editor in the remote desktop and enter a short test string. Confirm the result is visible inside the remote desktop. Return to view-only, then disconnect. A reachable port, a green WebSocket handshake or browser input frames alone cannot prove rendering and input reach the desktop.
3. Open the viewer in a separate browser profile without a Persona sign-in. It should ask for sign-in instead of opening the desktop.
4. From outside the Hub host, confirm the Guacamole web application's private port and `guacd` port 4822 are unavailable.

For GNOME, [desktop sharing](https://help.gnome.org/gnome-help/sharing-desktop.html) uses an active signed-in session. GNOME Remote Desktop also supports [a single-user headless session](https://github.com/GNOME/gnome-remote-desktop/blob/50.2/README.md#headless-single-user), useful for a computer that normally stays at the login screen. Configure the TLS certificate and a dedicated user on that computer. Keep the RDP listener on a private network path allowed to `guacd`.

## Disable or remove

```sh
personad extension disable guacamole-rdp
```

The extension's computer section and tunnel are unavailable while disabled. Use `personad extension enable guacamole-rdp` to restore them with the saved configuration. If nothing else uses the private gateway, stop it with `docker compose -f integrations/guacamole-rdp/deploy/compose.yaml down`, using the same key-file and project settings. Remove the two Nginx locations and the static viewer when retiring the gateway. To remove the extension while keeping its configuration for later, use `personad extension uninstall guacamole-rdp --keep-data`.
