# LiveKit local development

LiveKit and LiveKit Egress receive their configuration from Docker Compose environment variables. Secrets must stay in the ignored local `.env` file or in the deployment secret manager; do not add them to YAML files.

Required variables:

```dotenv
LIVEKIT_NODE_IP=127.0.0.1
LIVEKIT_API_KEY=<generate-a-key>
LIVEKIT_API_SECRET=<generate-a-secret>
REDIS_PASSWORD=<local-redis-password>
MINIO_ROOT_USER=<local-minio-user>
MINIO_ROOT_PASSWORD=<local-minio-password>
```

Validate the resolved Compose configuration without printing it:

```bash
docker compose config --quiet
```

The previous repository revision contained plaintext development credentials. Rotate those credentials anywhere they may have been reused before deploying this change.

## Browser QA on macOS / Windows / Docker Desktop

When the API runs natively (`go run cmd/api/main.go` on macOS or Windows, not inside a container), set `LIVEKIT_NODE_IP=127.0.0.1` and `LIVEKIT_NODE_PORT=17880` in the local backend `.env`. Use `host.docker.internal` only when the API process itself runs in a container. From a native process that name is resolved through the machine's hosts file: on macOS it did not resolve on the QA machine, and on Windows Docker Desktop writes it into `C:\Windows\System32\drivers\etc\hosts` with the LAN IP of the moment, which goes stale after a network change, so LiveKit admin calls (create/delete room, mute, screen share, whiteboard lock) hit the wrong machine and fail with `503 LIVEKIT_UNREACHABLE`.

The API calls LiveKit at `http://$LIVEKIT_NODE_IP:$LIVEKIT_NODE_PORT`. If that address is unreachable (DNS failure, connection refused, timeout), `POST /api/livestream/:id/start` returns `503` with `code: ERR_LIVE_UNAVAILABLE` and `reason: LIVEKIT_UNREACHABLE`, the session stays `scheduled`, and the API log shows `[LIVEKIT] mở phòng ... thất bại: không kết nối được LiveKit tại <host:port> ...` with the underlying error. At startup the API also probes that address in the background and logs `[LIVEKIT] CẢNH BÁO: không kết nối được LiveKit tại <host:port>` when it cannot connect. Missing LiveKit variables give the same `503` with `reason: LIVEKIT_NOT_CONFIGURED`. Check the two variables first (for example `host.docker.internal` only works when the API itself runs in a container). A `502` with `code: ERR_LIVE_ROOM_FAILED` means LiveKit answered but refused the request: `reason: LIVEKIT_AUTH_FAILED` (HTTP 401/403, twirp `unauthenticated` / `permission_denied`) means check `LIVEKIT_API_KEY` / `LIVEKIT_API_SECRET`; `reason: LIVEKIT_REQUEST_FAILED` is any other refusal.

The same classification applies to the in-room admin calls (`mute`, `kick`, `screenshare/start|stop`, `lock-whiteboard` / `unlock-whiteboard`): they return the `503` / `502` above instead of a raw `500`, and the API log shows `[LIVEKIT] <action> (phòng <room>) thất bại, <reason>, LiveKit tại <host:port> ...`. `POST /api/classes/:classId/sessions/start-now` keeps `503 ERR_ROOM_NOT_OPEN` but adds the same `reason` when the room failed to open because of LiveKit. The body also carries `session_id` (and `livestream_id` once a room is attached) of the class session that was created; retry with `POST .../start-now {"session_id": "..."}` to open the room of that same session (never creates another one; `409 ERR_START_NOW_SESSION_GONE` if it is no longer running). `POST /api/livestream/:id/join` on a session that is not live yet creates the room with the backend's standard config before issuing a token, and returns the same `503`/`502` instead of a token when LiveKit fails. Room deletion on end/delete never blocks the request; failures are logged as `[LIVEKIT] xoá phòng <room> của phiên <id> (...) thất bại, <reason> ...`.

Start the local-only ICE override:

```bash
docker compose -f docker-compose.yaml -f docker-compose.livekit-local.yaml up -d livekit
```

The override advertises `127.0.0.1` and exposes ICE TCP 7881 / UDP 7882 on loopback, matching the ports that LiveKit sends to a browser on the same machine. The existing HTTP mapping remains 17880. This override is for a browser on the Docker host; remote students need the deployment's reachable host/ICE configuration.

Create the demo teacher and class with `go run ./cmd/seed-livestream`. In the web app, sign in as `teacher.live@demo.com` / `Demo@123`, open the event in Lịch giảng dạy, then choose **Bắt đầu và vào phòng**. Students `student1@demo.com` and `student2@demo.com` are members of the class. Their course lesson links to the same room. Re-running the seed preserves session state and does not reset existing accounts.
