---
title: "Migrate from the Standalone Web UI"
weight: 25
---

The Controller image now serves the Web UI on its existing listener (port `7001` by default). The `composia-web` image, port `3000`, and username/password login are no longer part of the deployment. The Agent and CLI protocols have not changed.

## 1. Create a dedicated Web API key

Back up `config.yaml`, `.env`, and your Compose and proxy files. Keep your existing repository, state, and log mounts.

Generate a key with `openssl rand -hex 32`. Add it under `controller.access_tokens` in `config.yaml`, alongside any CLI or automation tokens you already use:

```yaml
controller:
  access_tokens:
    - name: web
      token: "REPLACE_WITH_GENERATED_KEY"
      web_login: true
```

If your old Web service had its own `WEB_CONTROLLER_ACCESS_TOKEN`, remove or disable that entry after the migration. Do not revoke keys still used by the CLI or automation. The Web key has Controller management access; store it as a secret.

## 2. Switch the deployment

With your **old Compose file** still in place, stop and remove only the retired Web container:

```bash
docker compose stop web
docker compose rm -f web
```

Remove the `web:` service from your Compose file or merge your local changes into the [current Compose file](https://forgejo.alexma.top/alexma233/composia/src/branch/main/docker-compose.yaml). Preserve your existing mounts, node tokens, and Controller settings. Remove the retired `WEB_CONTROLLER_*`, `WEB_BROWSER_CONTROLLER_ADDR`, `WEB_LOGIN_*`, and `WEB_SESSION_SECRET` variables from `.env`. Also remove `ORIGIN`, `HOST`, and `PORT` if they were set only for the old Web server.

Select a Controller image version that includes the Web UI, then upgrade it using the same Compose project:

```bash
docker compose pull controller
docker compose up -d controller
```

If you deployed Web on a separate host, stop the old Web container there and point its reverse proxy to the Controller instead. For a non-container deployment, install a Controller release binary that includes the UI, or [build one with the `webui` tag](/docs/developer-guide/source-build/#embed-the-web-ui).

## 3. Point the Web URL at the Controller

On the Controller host, open `http://localhost:7001`. For remote browser access, use HTTPS and proxy the whole UI origin to the Controller. Preserve the public `Host` and forward WebSocket upgrades and streaming responses. For example, with Caddy on the same host:

```caddyfile
composia.example.com {
    reverse_proxy 127.0.0.1:7001
}
```

Do not expose the unencrypted Controller listener to the public internet. If you use a separate static host, it must forward `/api/controller/*` to the Controller on the UI's own origin, including `/api/controller/ws/*`, and serve `index.html` for client routes. Keep the static build and Controller on the same release. Do not rewrite the request `Origin` or cache authenticated API responses.

If the old Web service sent custom upstream authentication headers, configure them at the reverse proxy where needed; never embed service credentials in the static frontend.

## 4. Verify the new setup

1. Open the Web UI and paste your dedicated API key into the sign-in form. The Controller exchanges it for an HTTP-only, 24-hour session cookie. Old login cookies are not accepted; a Controller process restart requires signing in again.
2. Open a container and check that logs stream and Terminal connects. Refresh the container page directly to check that the proxy serves client routes.
3. Confirm that existing Agent nodes reconnect and your CLI can still authenticate with its original Bearer token.

To roll back, restore the previous Controller and Web image versions, Compose and proxy files, and the previous `config.yaml` and `.env`. Do not remove data volumes to switch Web deployments.
