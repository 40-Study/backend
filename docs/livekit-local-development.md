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

## Browser QA on macOS / Docker Desktop

When the API runs directly on the Mac, set `LIVEKIT_NODE_IP=127.0.0.1` and `LIVEKIT_NODE_PORT=17880` in the local backend `.env`. `host.docker.internal` is intended for container-to-host traffic and did not resolve from the API process on the QA machine.

The API calls LiveKit at `http://$LIVEKIT_NODE_IP:$LIVEKIT_NODE_PORT`. If that address is unreachable (DNS failure, connection refused, timeout), `POST /api/livestream/:id/start` returns `503` with `code: ERR_LIVE_UNAVAILABLE` and `reason: LIVEKIT_UNREACHABLE`, the session stays `scheduled`, and the API log shows `[LIVEKIT] mở phòng ... thất bại: không kết nối được LiveKit tại <host:port> ...` with the underlying error. At startup the API also probes that address in the background and logs `[LIVEKIT] CẢNH BÁO: không kết nối được LiveKit tại <host:port>` when it cannot connect. Missing LiveKit variables give the same `503` with `reason: LIVEKIT_NOT_CONFIGURED`. Check the two variables first (for example `host.docker.internal` only works when the API itself runs in a container). A `502` with `reason: LIVEKIT_REQUEST_FAILED` means LiveKit answered but refused the request: check `LIVEKIT_API_KEY` / `LIVEKIT_API_SECRET`.

### Native runs: `LIVEKIT_NODE_IP` must reach the right machine

Every LiveKit admin command goes to `http://$LIVEKIT_NODE_IP:$LIVEKIT_NODE_PORT`, not only room creation: `CreateRoom`, `DeleteRoom` (end session), `UpdateParticipant` (approve screen share, mute a student), `UpdateRoomMetadata` (lock whiteboard), `RemoveParticipant` (kick) and `SendData`. Joining a room does **not** need that address (the join token is signed offline and the browser connects to `LIVEKIT_URL`), so a wrong `LIVEKIT_NODE_IP` leaves the room joinable while every admin command fails. Typical trap: `host.docker.internal` resolves through the host machine's `hosts` file when the API runs natively, and can point at a stale IP or at another LiveKit in the LAN (a `401 invalid API key` from `ListRooms` is the giveaway).

- Backend run natively (`go run`): `LIVEKIT_NODE_IP=127.0.0.1`.
- Backend run inside a container (production env file): `host.docker.internal` (or the LiveKit service name) is fine.

None of these failures are swallowed any more. Each admin command that fails returns the same body as room creation, so the web can say what is wrong:

| Situation | Status | `code` | `reason` |
| --- | --- | --- | --- |
| Variables missing | `503` | `ERR_LIVE_UNAVAILABLE` | `LIVEKIT_NOT_CONFIGURED` |
| Address unreachable (DNS, refused, timeout) | `503` | `ERR_LIVE_UNAVAILABLE` | `LIVEKIT_UNREACHABLE` |
| LiveKit answered but refused (wrong key/secret, bad request) | `502` | `ERR_LIVE_ROOM_FAILED` | `LIVEKIT_REQUEST_FAILED` |

The API log names the failing command and address, for example `[LIVEKIT] UpdateParticipant phòng <room> thất bại: không kết nối được LiveKit tại 127.0.0.1:7880 ...`. "Dạy ngay" (`POST /api/classes/:classId/sessions/start-now`) also returns this body when the room cannot be opened; the session it created stays on the schedule and a retry reopens the same room.

Start the local-only ICE override:

```bash
docker compose -f docker-compose.yaml -f docker-compose.livekit-local.yaml up -d livekit
```

The override advertises `127.0.0.1` and exposes ICE TCP 7881 / UDP 7882 on loopback, matching the ports that LiveKit sends to a browser on the same machine. The existing HTTP mapping remains 17880. This override is for a browser on the Docker host; remote students need the deployment's reachable host/ICE configuration.

Create the demo teacher and class with `go run ./cmd/seed-livestream`. In the web app, sign in as `teacher.live@demo.com` / `Demo@123`, open the event in Lịch giảng dạy, then choose **Bắt đầu và vào phòng**. Students `student1@demo.com` and `student2@demo.com` are members of the class. Their course lesson links to the same room. Re-running the seed preserves session state and does not reset existing accounts.
