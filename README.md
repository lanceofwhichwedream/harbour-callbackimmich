# Callback Immich (`harbour-callbackimmich`)

Lightweight, memory-efficient native **Go** background photo/video backup daemon and **Sailfish OS** Silica UI for [Immich](https://immich.app), built for the **Commodore Callback 8020** (Sailfish OS 5.3, `aarch64`).

## Why?

Running the Android Immich app under Sailfish AppSupport can consume **700+ MB RSS** in the background. `harbour-callbackimmich` replaces background photo/video backup with a pure-Go `systemd --user` daemon (`GOMEMLIMIT=32MiB`, `GOGC=50`) and a focused Sailfish Silica UI.

## Features

- **Low-RAM background backup:** Watches configured directories with `fsnotify` (with write-stabilization debounce) plus periodic scans, hashing sequentially and streaming uploads via `io.Pipe` + a 64 KB buffer so large videos are never buffered into memory.
- **Immich v2 & v3 compatible:** Detects server version via `GET /api/server/version`, deduplicates via SHA-1 `POST /api/assets/bulk-upload-check`, and sends v3-compliant `POST /api/assets` multipart fields (falling back to `deviceId`/`deviceAssetId` on v2 servers).
- **Device-aware gating:** Checks ConnMan Wi-Fi state and MCE battery level / charger state over system D-Bus before uploading (configurable Wi-Fi-only, charging-only, and minimum battery %).
- **Focused Sailfish Silica UI:**
  - **Main page:** Live service status, daemon RAM (`VmRSS`), Start/Stop service, autostart on boot toggle, backup counters, **Sync Now**, and **Retry Failed**.
  - **Server & Auth page:** Immich server URL, API key (stored `0600` in `~/.config/callback-immich/config.json`), optional self-signed TLS toggle, policy sliders, and live **Test** button (`GET /api/server/version` + `GET /api/users/me`).
  - **Backup Directories page:** Quick toggles for Sailfish Camera/Screenshots/Pictures/Videos, Android AppSupport DCIM/Pictures/Movies/Downloads, detected SD card `DCIM`, plus custom directory paths.
- **On-demand UI helper:** `harbour-callbackimmich-ctl.socket` activates the local control server on `127.0.0.1:18084` only while the UI is open and exits after 90 seconds idle.

## Security Notes

- API keys are stored in `~/.config/callback-immich/config.json` with mode `0600` and are never logged.
- Create a dedicated Immich API key with only the permissions needed for asset upload/check.
- Only enable **Allow self-signed TLS** if your Immich server is on a trusted private network (e.g. LAN/VPN) with a self-signed certificate.

## Build & Package

Requires Go 1.23+ and `rpmbuild`:

```sh
make test
make rpm
```

Outputs `dist/harbour-callbackimmich-1.0.0-1.aarch64.rpm`.

## Install on Sailfish OS (`aarch64`)

```sh
devel-su sh -c 'rpm -Uvh --replacepkgs /home/defaultuser/Downloads/harbour-callbackimmich-1.0.0-1.aarch64.rpm'
```

## License

MIT — see [LICENSE](LICENSE).
