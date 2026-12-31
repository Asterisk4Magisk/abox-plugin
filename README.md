# abox-plugin

Protocol plugins for [AsteriskBOX](https://github.com/Asterisk4Magisk/AsteriskBOX). Each plugin is a Go executable packaged as its own APK under the SagerNet native-plugin contract that AsteriskBOX (and husi) already use. The core starts the plugin as a supervised child process and forwards one outbound's TCP and UDP to the plugin's loopback SOCKS5 listener. The plugin carries that traffic to the server.

| Plugin | Plugin id | Outbound | Implementation |
| --- | --- | --- | --- |
| Sudoku | `sudoku-plugin` | `sudoku` (plugin only) | `transport/sudoku` (v1) and `transport/sudoku/tsudoku` (v2) from [Mihomo](https://github.com/MetaCubeX/mihomo) |
| VLESS (Xray) | `vless-plugin` | `vless` (optional) | [XTLS/Xray-core](https://github.com/XTLS/Xray-core) |

Each plugin's version is the upstream release it builds, kept in `android/gradle.properties` (see [Versions and releases](#versions-and-releases)).

## Layout

| Path | Contents |
| --- | --- |
| `sudoku/` | Go module for the Sudoku plugin: config parsing, SOCKS5 inbound, server dialer (mapping override and protect socket) |
| `vless/` | Go module for the VLESS plugin: config parsing, sing-box → Xray outbound translation, Xray instance with a SOCKS inbound, protect controller |
| `scripts/build.py` | Vendors dependencies, runs the host tests, cross-compiles for Android |
| `scripts/check_upstream.py` | Checks stable upstream releases, applies plugin version updates and decides whether a release is due; `test_check_upstream.py` covers it offline |
| `.github/workflows/` | `tidy.yml` (daily upstream updates) and `main.yml` (build and sign both plugins, release) |
| `android/common/` | Shared manifest and `BinaryProvider` |
| `android/<plugin>/` | Per-plugin Gradle module (resources only; the root build script configures it from the module name) |

## Build

You need Go (version in each `go.mod`), Python 3.10+, JDK 26, the Android SDK (platform 37.2), and an NDK.

```sh
python scripts/build.py test --plugin vless                    # host go vet + go test
python scripts/build.py build --plugin vless --out out/jni     # libvless.so for all four ABIs
cd android && ./gradlew :vless:assembleRelease                 # runs build.py itself
```

Release APKs come out unsigned in `android/<plugin>/build/outputs/apk/release`, as per-ABI splits plus a universal APK. AsteriskBOX accepts `org.asterisk.zcc.abox.plugin.*` packages only when they are signed with its own release key, so `main.yml` signs them the way AsteriskBOX's release workflow signs the app.

The build runs `go mod vendor` for each module. Both the host tests and Android builds use the same unmodified vendored packages.

### VLESS linker flag

Xray's Android build pulls in `github.com/wlynxg/anet`, which links to `net` internals. The VLESS build passes `-checklinkname=0`, as Xray's own release build does.

## Runtime contract

```
lib<plugin>.so -c <config.json>
lib<plugin>.so -version
```

Both plugins take a `proxies` array with at least one entry. BOX starts one process per plugin with one local SOCKS listener per entry.

```json
{
  "proxies": [
    {
      "listen": "127.0.0.1:40001",
      "dial": "127.0.0.1:40002",
      "log_level": "warn",
      "outbound": { "type": "vless", "server": "example.com", "server_port": 443, "uuid": "..." }
    }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `listen` | Loopback SOCKS5 address. CONNECT opens a proxied stream. UDP ASSOCIATE uses the selected protocol's datagram transport. |
| `dial` | Optional. Every TCP and UDP server connection goes to this address instead, which is the core's loopback mapping inbound. SNI, Host and the handshake still use `outbound.server`. |
| `dial_proxy` | Optional for VLESS XDRIVE in ROOT mode. The core's loopback SOCKS5 inbound relays connections to the storage service. |
| `protect_path` | Optional for nodes that dial the server directly in VPN mode. Direct VLESS nodes share the same protect socket. A rejected protect fails the dial. |
| `log_level` | `debug`, `info`, `warn` (default), `error` or `silent`, written to stderr. VLESS uses the first entry's level for the shared Xray instance. |
| `outbound` | A sing-box outbound object of the plugin's type. |

The process exits 0 on SIGTERM or SIGINT, 1 on a config or start error, and 2 on bad arguments. Proxy environment variables are cleared at start.

### Sudoku outbound

One process can serve both versions. Both use `server`, `server_port`, `key`, `ascii` and `padding_rate` (a fraction from 0 to 1, default 0). Server names are resolved with bionic's `getaddrinfo` only when `dial` is unset. The mapping and protect socket apply to all transports, including WebSocket, native UDP and HTTP/3.

- **v1** uses `aead`, `custom_tables`, `enable_pure_downlink`, `multiplex` and `httpmask` (`disable`, `mode`, `tls`, `host`, `path_root`). The default table mode is `prefer_entropy`.
- **v2** sets `server_key` to the server public key and `key` to the user private key. The default table mode is `prefer_ascii`. `conns` controls the session pool (default 2, range 1–256). `udp_mode` defaults to `on` for native UDP. `off` carries UDP over TCP and `force` carries TCP over QUIC too. For HTTP transport, set `httpht.enable` and optionally `httpht.host` to a URL prefix. Both TCP and UDP then use HTTP, with `force` selecting HTTP/3 and requiring an HTTPS URL.

AsteriskBOX requires Sudoku plugin versionCode 3 or newer. Old fields such as `padding_min`, `padding_max`, `custom_table`, flat HTTP mask settings and `httpmask.multiplex` are ignored. Set the current fields explicitly when upgrading.

The SOCKS hand-off does not publish local services. `reverse.routes` is rejected.

### VLESS outbound

The plugin translates a sing-box `vless` outbound, plus AsteriskBOX's Xray extension fields, into an Xray `vless` outbound. The mapping follows AsteriskNG's link handling.

| sing-box / extension field | Xray |
| --- | --- |
| `server`, `server_port`, `uuid`, `flow` | `settings.address/port/id/flow` |
| `encryption` (extension, default `none`) | `settings.encryption` (VLESS Encryption) |
| `tls` (`server_name`, `alpn`, `utls.fingerprint`, `ech.config`) | `tlsSettings` (`serverName`, `alpn`, `fingerprint`, `echConfigList`) |
| `tls.pinned_peer_cert_sha256` (extension) | `tlsSettings.pinnedPeerCertSha256` |
| `tls.reality` (`public_key`, `short_id`, `spider_x`, `mldsa65_verify`) | `realitySettings` (`password`, `shortId`, `spiderX`, `mldsa65Verify`); fingerprint defaults to `chrome` |
| `transport` `ws`, `grpc` (`authority`, `multi_mode`), `httpupgrade` | `websocket`, `grpc`, `httpupgrade` |
| `transport` `xhttp`, `mkcp`, `raw` (extension types) | `xhttp`, `mkcp`, `raw` (with `http` header camouflage) |
| `transport` `xdrive` (`service`, `endpoint`, `secrets`, `extra`) | `xdriveSettings`. Explicit fields override `extra`. XDRIVE requires VLESS Encryption. The plugin omits `flow` and Xray enables native VLESS multiplexing automatically. |
| `xray_finalmask` (extension) | `streamSettings.finalmask`, deep-merged |
| `xray_stream_settings` (extension) | deep-merged over the generated `streamSettings` last |

XDRIVE uses `transport.endpoint` starting with v26.12.31 (versionCode 6). Reconfigure existing nodes on both peers. For [S3](https://github.com/XTLS/Xray-core/blob/v26.12.31/transport/internet/xdrive/s3.md), supply the full bucket URL and put the object prefix in `transport.extra.s3.prefix`. For [database storage](https://github.com/XTLS/Xray-core/blob/v26.12.31/transport/internet/xdrive/db.md), set `service` to `db` and use a MySQL, PostgreSQL or Redis endpoint.

For Google Drive, S3 and database storage, Xray dials `server` and `server_port` unless `xray_stream_settings.address` overrides the destination. Template requests use the hosts in their URLs by default.

Not supported, with an error at start:

- `tls.insecure`. Pin the certificate with `tls.pinned_peer_cert_sha256` instead.
- `transport` `http` and `quic`: Xray has no such transports. Use XHTTP.
- sing-box `multiplex`. Leave it disabled even when Xray enables native VLESS multiplexing for XDRIVE.
- Plaintext VLESS (no TLS, no REALITY, `encryption` `none`) to a public IP or domain: Xray refuses this config. It is allowed only for private addresses.

The plugin ignores `packet_encoding`. Xray selects the UDP encoding.

## Versions and releases

- Each plugin APK is versioned on its own. `<plugin>VersionName` in `android/gradle.properties` is the upstream release tag as is, for example `v26.11.9` or `v1.19.36`; a plugin-only change on the same upstream release appends `-android.N` (`v26.11.9-android.1`). `<plugin>VersionCode` grows by one with every version change.
- A release carries both plugins and is tagged with its UTC build time, `yyyyMMddHHmm` (for example `202611111530`). It is due when either plugin's version differs from the latest published release, which is read from the release's asset names `<plugin>-plugin_<versionName>-<versionCode>-<abi>.apk`. The release notes list both plugins and mark each one new, updated or unchanged; an unchanged plugin is published again with the same version.
- `tidy.yml` checks both upstreams daily at 00:00 UTC (08:00 UTC+8), or manually. It follows stable releases only (no drafts or prereleases) and never moves a plugin backwards. An update repins the Go module (Xray by the tag's commit, because its tags lack the `/v26` module suffix; Mihomo directly by release tag), runs `go mod tidy`, resets the revision, bumps versionCode, runs the plugin's tests and commits to `main`. Whenever a release is due, it dispatches `main.yml` with `release` on `main`; that also retries a failed release and releases a plugin-only version bump.
- `main.yml` tests and builds both plugins on pushes and pull requests to `main`, and on manual runs, and uploads them as the `sudoku-plugin` and `vless-plugin` artifacts. A manual run with `release` (from `main` only) also tags the build and publishes a GitHub Release when one is due; otherwise it publishes nothing.
- APKs are signed with zipalign and apksigner from the repository secrets `RELEASE_KEYSTORE_BASE64`, `RELEASE_KEYSTORE_PASSWORD`, `RELEASE_KEY_ALIAS` and optionally `RELEASE_KEY_PASSWORD` (it defaults to the keystore password), the same secrets and steps as AsteriskBOX. Pull request builds get no secrets and upload unsigned APKs (`-unsigned` before the ABI).

To release a plugin-only change, set `<plugin>VersionName` to the next `-android.N` and raise `<plugin>VersionCode` in the same commit. The next `tidy.yml` run releases it, or run `main.yml` with `release`. A version change without a higher versionCode fails the release check.

To check or apply upstream updates locally (Python 3.12+; `GH_TOKEN` raises the GitHub API rate limit):

```sh
python scripts/check_upstream.py
python scripts/check_upstream.py --apply
python -m unittest discover -s scripts -p 'test_check_upstream.py'
```

## AsteriskBOX integration

Each APK declares:

- application id and provider authority prefix `org.asterisk.zcc.abox.plugin.<plugin>`
- plugin id `<plugin>-plugin`
- executable `lib<plugin>.so`, extracted to `nativeLibraryDir` (`useLegacyPackaging = true`)

AsteriskBOX lists both plugins under the `org.asterisk.zcc.abox.plugin.` publisher. Sudoku is required for `sudoku` outbounds. VLESS is optional: with the switch on, every `vless` outbound runs through the plugin. With the switch off, the built-in sing-box core runs it, the extension fields are stripped, and nodes that need Xray-only features (XHTTP, mKCP, raw header camouflage, VLESS Encryption, gRPC extras, pinned certificates, ML-DSA-65, finalmask, stream overrides) refuse to start with a message that names the plugin.

## Tests

- Sudoku `TestEndToEnd` starts an in-process Sudoku v1 server from the same transport package. It drives TCP and UDP echo through the plugin for plain TCP and the HTTPMask `legacy`, `stream`, `poll` and `ws` modes, each with multiplex off and on. Every case dials through a mapping forwarder to an unresolvable server name.
- VLESS `TestTranslate` checks the translated outbound against the stream settings AsteriskNG generates for the same node. `TestEndToEnd` starts an in-process Xray VLESS server and drives TCP and UDP echo through the plugin over raw, WebSocket, gRPC, HTTPUpgrade, XHTTP (packet-up, and stream-one over TLS), pinned TLS, Vision over TLS, REALITY Vision, VLESS Encryption, and the mapping dial. `TestTranslatedConfigsBuild` checks that the remaining shapes (mKCP finalmask, raw HTTP header, gRPC multi, XHTTP extra, REALITY spiderX, stream override) build in Xray.
- `TestProtectedDial` (Linux only, both plugins) checks the protect-socket exchange. The VLESS plugin also checks that a rejected protect fails the dial.

The Android test binaries pass on an API 37 x86_64 AVD as root, because the shell SELinux domain cannot bind unix sockets in `/data/local/tmp`. Each installed APK's provider returns the executable path, and the executable runs under the plugin's own UID.

## License

GPL-3.0. See [LICENSE](LICENSE). The bundled Mihomo code is GPL-3.0, and Xray-core is MPL-2.0.
