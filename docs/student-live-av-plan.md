# Student camera and microphone

## Outcome

Students may enable their own camera and microphone as soon as they join. Devices remain off initially. Teachers may turn off either active track, without revoking permission or remotely turning devices on. Students may turn a device back on themselves.

## Approach

Revoking publish permission would require a separate approval flow and conflicts with the requested default access. Use LiveKit's server-side track mute instead, preserving participant permissions.

## Steps

1. Grant student join tokens camera and microphone sources, while keeping screen sharing separately approved.
2. Make screen-share approval add screen sources and revocation restore camera/microphone access.
3. Extend the existing authenticated mute API with optional `source` (`microphone` by default, or `camera`). Keep session-manager and participant checks.
4. Add teacher camera-off actions on mobile and web. Show student media controls on web; mobile already follows LiveKit source permissions.
5. Test default grants, screen-share transitions, track selection, authorization, and client controls. Run relevant analysis and type checks, restart local backend, and reload a running Flutter app when available.

## Boundaries

No database migration, automatic capture, remote unmute, new dependency, or change to room membership/whiteboard authorization. Preserve missing bank-account configuration as a separate pending issue.

## Verification

Backend tests must prove teachers cannot mute another source accidentally and students cannot moderate peers. Client tests must prove student controls and teacher camera/microphone actions. Actual media transport needs an authenticated two-client session; report any unverified device behavior.

## Results

- Backend unit tests cover new/returning student joins, token source restrictions, source-specific SDK requests, teacher authorization, invalid sources, and screen-share transitions.
- Mobile suite: 51 tests passed; an additional default-controls test passed in a 15-test screen run.
- Web: 31 tests passed; TypeScript and changed-source ESLint passed.
- Flutter analyzer exited successfully with 868 existing informational diagnostics, no errors/warnings. iPhone 17 hot reload succeeded.
- Backend restarted with migration skipped per user request; `/api/health` returned `status: ok`.
- A broader test selection timed out in PostgreSQL recording integration. Focused unit tests passed; two-device media transport was not tested.
- MASVS-AUTH: room-manager and student-membership checks remain server-side. MASVS-PRIVACY: no automatic capture or remote unmute. MASVS-NETWORK: no TLS or token validation weakened.
