# Changelog

All notable changes to JINX are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.2.0] - 2026-11-30

### Features

- **desktop**: Rebuild the native macOS desktop client into the manager-facing **JINX 运营监看台** with 4 focused views (`运营总览`, `互动明细`, `监控管理`, `系统与设置`), full original comments & AI replies, featured lead highlights (`精选线索`), direct browser links (`打开原页面`), and one-click target controls.
- **console**: Add executive monitor endpoints (`GET /console/v1/monitor/overview`, `GET /console/v1/monitor/feed`, `GET /console/v1/monitor/targets`, `POST /console/v1/monitor/targets/toggle`) and `POST /console/v1/connectors/{platform}/targets` while keeping all existing `/console/v1/*` routes backward-compatible.
- **dispatcher**: Persist bounded 14-day/2000-item monitor interaction logs (`monitor_feed.jsonl`) and expose `GET /api/v1/monitor/feed` and `GET /api/v1/monitor/summary` with daily funnel counts.
- **connectors**: Add validated target `url`, `source` (`static`/`search`), per-target daily stats, and persistent `POST /v1/control/targets` switches for Bilibili videos, keyword searches, and V2EX topics.

### Bug Fixes

- **desktop**: Pass `run.Revision` instead of `Controls.Revision` in `CancelRun`, map `v2ex:` container prefixes to `V2EX`, and make overview alerts jump directly to the relevant detail drawer.

## [0.1.0] - 2026-11-28

### Features

- **connector-protocol**: Add Connector Protocol v1.1 auto-discovery, heartbeat watchdog, and Bilibili backfill support.
- **connectors**: Add Bilibili keyword video discovery, reply examples, `agy_cli` execution backend, and V2EX connector with cross-platform passthrough forward rules.
- **release**: Initial public release under Apache-2.0 with local quick-start workflow and HIG Dock icon for desktop.
