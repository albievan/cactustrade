# Reliability notes (owner's request R95, 2026-12-05)

The owner asked for the running application to be watched while it trades, for notes on
what would make the application and its trades more reliable, for the fixes to be made in
the background, and for a summary every 6 hours.

Rules for this work (CLAUDE.md applies in full):
- Read-only watching: `deploy.sh --status`, `docker logs cactustrade-app-1`, the app's own
  pages. No database edits, no secrets read, no orders sent, nothing real-money.
- A fix lands only with `make check` green, committed and pushed on main.
- It is deployed only when `./deploy.sh --trading-check --dockerdesktop` returns 0, with one
  minor version bump per deployed version.
- No money guardrail is weakened, bypassed or made configurable.
- Other projects' containers are not touched.

## Summaries

| When (UTC) | Covers |
|---|---|
| 2026-12-05 02:00 | Start of watching (below) |
| 2026-12-05 08:20 | 02:00–08:20: quiet weekend; disk full blocked Docker; nothing fixed or deployed |
| 2026-12-05 15:07 | 08:20–15:07: quiet weekend; Docker restarted 13:40; two test fixes; nothing deployed |
| 2026-12-05 21:12 | 15:07–21:12: quiet weekend; owner upgraded to 0.18.0 and 0.19.0; nothing fixed or deployed by the watcher |
| 2026-12-06 03:14 | 21:12–03:14: quiet weekend; 0.19.0 healthy throughout; nothing fixed or deployed |
| 2026-12-06 09:16 | 03:14–09:16: quiet weekend; 0.19.0 healthy; three 1 s demo stream drops; nothing fixed or deployed |
| 2026-12-06 15:17 | 09:16–15:17: quiet weekend; owner upgraded to 0.20.0 and 0.22.0; nothing fixed or deployed by the watcher |
| 2026-12-06 21:20 | 15:17–21:20: owner upgraded to 0.23.0, 0.25.0, 0.28.0; eToro refused crypto orders (real and demo), nothing opened; nothing fixed or deployed by the watcher |
| 2026-12-07 03:22 | 21:20–03:22: 0.28.0 healthy; demo agent running, two demo orders filled; one 1 s stream drop; nothing fixed or deployed |
| 2026-12-07 09:24 | 03:22–09:24: 0.28.0 healthy; demo agents running from the LSE open, one demo order filled; nothing fixed or deployed |
| 2026-12-07 15:25 | 09:24–15:25: 0.28.0 healthy; real-account orders and closes 14:30–14:44, T212 order missing (404 loop), close_order_info 404s; new candidates 8–10; nothing fixed or deployed |
| 2026-12-07 21:26 | 15:25–21:26: 0.28.0 healthy; demo agent with up to 13 positions; candidates 7–10 recurring (order flow, left alone); nothing fixed or deployed |
| 2026-12-08 03:27 | 21:26–03:27: 0.28.0 healthy; live and demo agents during ASX, two real orders filled cleanly; one 1 s stream drop; no ERRORs; nothing fixed or deployed |
| 2026-12-08 09:29 | 03:27–09:29: 0.28.0 healthy; live and demo agents traded ASX then LSE, orders filled cleanly, one `close_order_info` 404 (candidate 9); nothing fixed or deployed |

| 2026-12-08 15:31 | 09:29–15:31: 0.28.0 healthy, live/demo/T212 agents traded LSE, real position count 2→7; one real open rejected by eToro min-pip (candidate 11); candidate 10 every ~5 min; nothing fixed or deployed |
| 2026-12-08 21:33 | 15:31–21:33: 0.28.0 healthy, agents traded NYSE, orders filled 1–2 s, candidate 12 rate limits handled; nothing fixed or deployed |
| 2026-12-09 03:35 | 21:33–03:35: 0.29.0 healthy, live and demo agents in the ASX session, one real close with a `close_order_info` 404 (candidate 9), TLS noise only; nothing fixed or deployed |
| 2026-12-09 09:37 | 03:35–09:37: 0.30.0 healthy, no orders, no ERRORs, demo and T212 agents running in LSE; nothing fixed or deployed |
| 2026-12-09 15:39 | 09:37–15:39: 0.30.0 healthy, live/demo/T212 agents in LSE, no orders, no ERRORs; candle rate limits (candidate 12) from the US open; nothing fixed or deployed |

| 2026-12-09 21:41 | 15:39–21:41: 0.31.0 healthy (owner's deploy 18:29), live/demo/T212 agents in NYSE, no orders, no ERRORs; rate limits handled; nothing fixed or deployed |
| 2026-12-10 03:43 | 21:41–03:43: 0.31.0 healthy, live and demo agents in the ASX session, no orders or ERRORs, one stream drop; nothing fixed or deployed |
| 2026-12-10 09:45 | 03:43–09:45: 0.31.0 healthy, agents in ASX then LSE, no orders or ERRORs, one 1 s stream drop; nothing fixed or deployed |
| 2026-12-10 15:47 | 09:45–15:47: 0.31.0 healthy, agents in LSE, no orders or ERRORs; candle rate limits (candidate 12) from the US open, handled; nothing fixed or deployed |
| 2026-12-10 21:49 | 15:47–21:49: 0.31.0 healthy, live/demo/T212 agents in NYSE, orders filled in 1–2 s, no ERRORs in the last 70 min; candidates 7–10 and 12 recurring (order flow, left alone); 0.32.0 waits for an exit-0 trading check; nothing fixed or deployed |
| 2026-12-11 03:51 | 21:49–03:51: 0.32.0 healthy (deployed 21:50), live/demo agents in ASX, real opens filled in 1–2 s apart from one min-pip rejection (candidate 11); one non-conforming-fill close (candidate 15); about 15 demo crypto opens refused by eToro from 02:10 (candidate 6); nothing fixed or deployed |
| 2026-12-11 09:54 | 03:51–09:54: 0.32.0 healthy, live/demo/T212 agents in ASX then LSE, no ERRORs; demo crypto opens still refused by eToro (candidate 6, last 09:45 and 09:50), nothing opened; nothing fixed or deployed |
| 2026-12-11 15:55 | 09:54–15:55: 0.32.0 healthy, agents in LSE then the NYSE open, no ERRORs, real opens filled in 1–2 s; candidates 6, 7, 10, 12 recurring (order flow, left alone); nothing fixed or deployed |
| 2026-12-11 22:15 | 15:55–22:15: 0.32.0 healthy through NYSE, no ERRORs; app container restarted cleanly at 22:15 (cause unknown), live agent paused by design; nothing fixed or deployed |
| 2026-12-12 04:18 | 22:15–04:18: 0.32.0 healthy, demo agent running with 4 positions, no ERRORs, no orders, one demo `order_lookup` 404 (candidate 7); nothing fixed or deployed |
| 2026-12-12 10:20 | 04:18–10:20: 0.32.0 healthy, demo agent running with 4 positions, no ERRORs, `order_lookup` 404s (candidate 7), one T212 HTTP 500 (one-off); watcher container disk full; nothing fixed or deployed |
| 2026-12-12 18:20 | 10:20–18:20: 0.32.0 healthy, demo agent running with 4 positions; hours 10:20–17:10 not watched (no notes, watcher disk full); last 70 min quiet, no ERRORs; nothing fixed or deployed |
| 2026-12-13 00:23 | 18:20–00:23: 0.32.0 healthy, demo agent running with 4 positions, live agent with 1; no ERRORs, one 1 s stream drop, TLS noise; 20:2x–22:2x passes partly blind (watcher disk full); nothing fixed or deployed |
| 2026-12-13 06:25 | 00:23–06:25: 0.32.0 healthy, live agent 1 position, demo agent 4; no WARN or ERROR lines, no orders; nothing fixed or deployed |
| 2026-12-13 12:27 | 06:25–12:27: 0.32.0 healthy, live agent 1 position, demo agent 4; Sunday, no WARN or ERROR lines, no orders; nothing fixed or deployed |
| 2026-12-13 18:28 | 12:27–18:28: 0.32.0 healthy, live agent 1 position, demo agent 4; Sunday, no orders or ERRORs, one 1 s stream drop (13:19) and one paired portfolio "unexpected EOF" (18:25); nothing fixed or deployed |
| 2026-12-14 01:10 | 18:28–01:10: 0.32.0 healthy; stack restarted ~21:07 (cause unknown), live agent paused by design (OD26), demo agent 4–5 positions; no ERRORs, no orders; nothing fixed or deployed |
| 2026-12-14 07:12 | 01:10–07:12: 0.32.0 healthy, demo agent 2 positions, live agent paused (OD26); no ERRORs, three 1 s stream drops, one non-conforming-fill close (candidate 15, guard worked); nothing fixed or deployed |
| 2026-12-14 13:15 | 07:12–13:15: 0.32.0 healthy, demo agent 2 positions, T212 agent in LSE, live agent paused; two D84 recovered closes at 08:03 (one `close_order_info` 404, candidate 9), short stream drops, no ERRORs; nothing fixed or deployed |
| 2026-12-14 19:50 | 13:15–19:50: 0.32.0 healthy (stack restart 13:47), NYSE open real opens filled, no ERRORs; candidates 7–10, 12, 16 recurring (order flow, left alone), T212 market_order 400s at 17:10–17:25 for the owner; nothing fixed or deployed |
| 2026-12-15 01:52 | 19:50–01:52: 0.32.0 healthy, no ERRORs; NYSE flatten closes at 20:50 (candidate 9 404s), research runs `failed:true` at 22:02 (watch), short demo stream drops; ASX agents running; nothing fixed or deployed |
| 2026-12-15 07:54 | 01:52–07:54: 0.32.0 healthy, ASX agents ran until 05:00, no ERRORs, no orders, short demo stream drops; watcher disk full again; nothing fixed or deployed |
| 2026-12-15 13:56 | 07:54–13:56: 0.32.0 healthy, live/demo/T212 agents in LSE, no ERRORs or orders, one T212 HTTP 520 (one-off); nothing fixed or deployed |
| 2026-12-15 19:58 | 13:56–19:58: 0.32.0 healthy, agents in LSE then NYSE, no ERRORs or orders, candle rate limits (candidate 12) handled, one 1 s demo stream drop; nothing fixed or deployed |
| 2026-12-16 02:00 | 19:58–02:00: 0.32.0 healthy, NYSE then ASX agents, no ERRORs or orders, one 1 s stream drop, research `failed:true` at 22:02 (watch); watcher disk full; nothing fixed or deployed |
| 2026-12-16 08:04 | 02:00–08:04: 0.32.0 healthy, no ERRORs or orders, one network outage 03:01–03:08 (reads only, recovered), short stream drops; LSE agents running; nothing fixed or deployed |
| 2026-12-16 14:05 | 08:04–14:05: 0.32.0 healthy, live/demo/T212 agents in LSE, no ERRORs or orders, three 1 s demo stream drops; nothing fixed or deployed |
| 2026-12-16 20:08 | 14:05–20:08: 0.32.0 healthy, live/demo/T212 agents in LSE then NYSE, no ERRORs or orders, candle/search rate limits (candidate 12) handled; nothing fixed or deployed |
| 2026-12-17 02:27 | 20:08–02:27: 0.32.0 healthy, app container restarted 21:24 (cause unknown, clean start), no ERRORs or orders, two 1 s demo stream drops, research `failed:true` at 22:04 (watch); nothing fixed or deployed |
| 2026-12-17 08:28 | 02:27–08:28: 0.32.0 healthy, ASX demo agent until 05:00, LSE agents running at 08:00, no ERRORs or orders, four 1 s demo stream drops; nothing fixed or deployed |
| 2026-12-17 14:43 | 08:28–14:43: 0.32.0 healthy, LSE demo/T212 agents running, no ERRORs or orders; one blind pass (11:2x, watcher disk full); stack restarted 12:42 (cause unknown, clean); nothing fixed or deployed |
| 2026-12-17 20:45 | 14:43–20:45: 0.32.0 healthy, demo/T212 agents in LSE then NYSE, no ERRORs or orders, candle rate limits (candidate 12) handled, a few 1 s demo stream drops; nothing fixed or deployed |
| 2026-12-18 02:47 | 20:45–02:47: 0.32.0 healthy, demo agent in ASX from ~23:00, no ERRORs or orders, a few 1 s stream drops, research `failed:true` at 22:02 (watch); nothing fixed or deployed |
| 2026-12-18 08:49 | 02:47–08:49: 0.32.0 healthy, demo agent in ASX until 05:00, LSE demo/T212 agents running from 08:00, no ERRORs or orders; nothing fixed or deployed |
| 2026-12-18 14:50 | 08:49–14:50: 0.32.0 healthy, demo/T212 agents in LSE, no ERRORs or orders, candle rate limits (candidate 12) every 5 min from 14:30, handled; nothing fixed or deployed |
| 2026-12-18 20:54 | 14:50–20:54: 0.32.0 healthy, demo/T212 agents in LSE then NYSE, no ERRORs or orders, occasional candle rate limits (candidate 12) handled; nothing fixed or deployed |
| 2026-12-19 18:56 | 20:54–18:56 (notes for 00:5x–17:5x are missing): 0.32.0 healthy (app up 2 days), last 70 min no ERRORs or orders, two 1 s stream drops, five failed sign-ins then the login limiter (429) then a success at 17:57; nothing fixed or deployed |
| 2026-12-20 00:57 | 18:56–00:57: 0.32.0 healthy, not trading, no ERRORs, no orders, quiet last 70 min; notes for 21:5x and 22:5x missing; nothing fixed or deployed |
| 2026-12-20 08:05 | 00:57–08:05: 0.32.0 healthy, no ERRORs or orders, one 1 s stream drop; passes 05:5x–07:5x blind (watcher disk read-only); stack restarted ~08:04 (cause unknown); nothing fixed or deployed |
| 2026-12-20 14:06 | 08:05–14:06: 0.32.0 healthy since the 08:04 restart, Sunday, not trading, no ERRORs or orders, two 1 s demo stream drops; nothing fixed or deployed |
| 2026-12-20 20:07 | 14:06–20:07: 0.32.0 healthy, Sunday, not trading, no WARN or ERROR lines, no orders; nothing fixed or deployed |
| 2026-12-21 02:09 | 20:07–02:09: 0.32.0 healthy, demo agent running in ASX from ~23:00, no ERRORs or orders, TLS noise, research `failed:true` at 22:04 (watch); nothing fixed or deployed |
| 2026-12-21 08:11 | 02:09–08:11: 0.32.0 healthy, demo agent in ASX until 05:00, demo/T212 agents in LSE from 08:00, no WARN/ERROR lines or orders; nothing fixed or deployed |
| 2026-12-21 14:14 | 08:11–14:14: 0.32.0 healthy, demo/T212 agents in LSE, no ERRORs or orders, one 1 s demo stream drop (11:24); nothing fixed or deployed |
| 2026-12-21 20:16 | 14:14–20:16: 0.32.0 healthy, demo/T212 agents in LSE then NYSE, no ERRORs or orders, candle rate limits (candidate 12) every 5 min handled, two 1 s stream drops (18:52, 20:08); nothing fixed or deployed |
| 2026-12-22 02:20 | 20:16–02:20: owner deployed 0.33.0 (build 605) at 21:02, healthy since; no WARN/ERROR lines or orders after the restart, not trading; nothing fixed or deployed by the watcher |
| 2026-12-22 08:20 | 02:20–08:20: 0.33.0 healthy, no orders or ERRORs, one demo "unexpected EOF" (03:38) and one 1 s stream drop (07:33), T212 agent running in LSE from 08:00; nothing fixed or deployed |
| 2026-12-22 14:21 | 08:20–14:21: 0.33.0 healthy, demo/T212 agents in LSE, no ERRORs or orders, two handled WARNs (09:35) and one 1 s demo stream drop (11:42); nothing fixed or deployed |
| 2026-12-22 20:23 | 14:21–20:23: 0.33.0 healthy, T212 agent in LSE then NYSE, no WARN/ERROR lines or orders; nothing fixed or deployed |
| 2026-12-23 02:25 | 20:23–02:25: 0.33.0 healthy, not trading after NYSE, no ERRORs or orders, TLS noise (22:25), one 1 s demo stream drop (01:57) and one demo "unexpected EOF" (02:08), research `failed:true` at 22:02 (watch); nothing fixed or deployed |
| 2026-12-23 08:27 | 02:25–08:27: 0.33.0 healthy, no ERRORs or orders, three recovered 1 s demo stream drops, T212 agent running in LSE from 08:00; nothing fixed or deployed |
| 2026-12-23 14:29 | 08:27–14:29: 0.33.0 healthy, T212 agent in LSE, no ERRORs or orders, four recovered 1–2 s demo stream drops; nothing fixed or deployed |
| 2026-12-23 20:31 | 14:29–20:31: 0.33.0 healthy, T212 agent in LSE then NYSE, no ERRORs or orders, two recovered 1 s demo stream drops, TLS noise (20:20); nothing fixed or deployed |
| 2026-12-24 02:33 | 20:31–02:33: 0.33.0 healthy, demo agent in ASX from ~23:00, no ERRORs or orders, TLS noise, one 1 s demo stream drop (00:56), two demo "unexpected EOF" reads (02:07, 02:09); nothing fixed or deployed |
| 2026-12-24 08:36 | 02:33–08:36: 0.33.0 healthy, demo agent in ASX then demo/T212 agents in LSE, no ERRORs or orders, one 40 s DNS outage at 03:06 (reads only, recovered), TLS noise; nothing fixed or deployed |
| 2026-12-24 14:38 | 08:36–14:38: 0.33.0 healthy, demo/T212 agents in LSE then the NYSE open, no ERRORs or orders, TLS noise, candle rate limits (candidate 12) from 14:30 handled; nothing fixed or deployed |
| 2026-12-24 20:41 | 14:38–20:41: 0.33.0 healthy, demo/T212 agents in NYSE until 18:00, no ERRORs or orders, handled candle rate limits (candidate 12), one 1 s demo stream drop (19:59); nothing fixed or deployed |
| 2026-12-25 08:28 | 20:41–08:28: 0.33.0 healthy and quiet to 23:4x (no ERRORs or orders); passes 00:4x–07:4x blind (watcher /tmp read-only); stack restarted 08:27 (cause unknown, clean); nothing fixed or deployed |
| 2026-12-25 15:08 | 08:28–15:08: 0.33.0 healthy, second unexplained clean stack restart at 11:06, no ERRORs or orders, TLS noise only; nothing fixed or deployed |
| 2026-12-25 21:10 | 15:08–21:10: 0.33.0 healthy (up ~10 h), not trading, no WARN/ERROR lines or orders after 15:08; nothing fixed or deployed |
| 2026-12-26 03:12 | 21:10–03:12: 0.33.0 healthy (up ~16 h), not trading, no ERRORs or orders, two TLS warnings (22:25); nothing fixed or deployed |
| 2026-12-26 09:14 | 03:12–09:14: 0.33.0 healthy (up ~22 h), not trading, no ERRORs or orders, two handled T212 account_summary HTTP 500 WARNs (06:11, 06:12); nothing fixed or deployed |
| 2026-12-26 15:31 | 09:14–15:31: 0.33.0 healthy, not trading, no ERRORs or orders, quiet to 13:1x; unexplained clean stack restart at 14:30 (third in two days), agents back running; nothing fixed or deployed |
| 2026-12-26 21:33 | 15:31–21:33: 0.33.0 healthy (up ~7 h since the 14:30 restart), not trading, no ERRORs or orders, one TLS WARN pair (17:30); nothing fixed or deployed |
| 2026-12-27 03:34 | 21:33–03:34: 0.33.0 healthy (up ~13 h), not trading, no WARN/ERROR lines or orders, history sync, backups and learning hub fine; nothing fixed or deployed |
| 2026-12-27 09:37 | 03:34–09:37: 0.33.0 healthy (up ~19 h), Sunday, not trading, no WARN/ERROR lines or orders; nothing fixed or deployed |
| 2026-12-27 15:38 | 09:37–15:38: 0.33.0 healthy (up ~25 h), Sunday, not trading, no ERRORs or orders, one TLS WARN burst (10:03); nothing fixed or deployed |
| 2026-12-27 21:40 | 15:38–21:40: 0.33.0 healthy (up ~32 h), Sunday, not trading, no WARN/ERROR lines or orders, sync, learning hub and backups fine; nothing fixed or deployed |
| 2026-12-28 03:41 | 21:40–03:41: 0.33.0 healthy (up ~37 h), not trading, no WARN/ERROR lines or orders, sync, learning hub and backups fine; nothing fixed or deployed |
| 2026-12-28 09:44 | 03:41–09:44: 0.33.0 healthy (up ~43 h), not trading, no ERRORs or orders, one harmless TLS WARN pair (07:50), sync, learning hub and backups fine; nothing fixed or deployed |
| 2026-12-28 15:45 | 09:44–15:45: 0.33.0 healthy (up ~48 h), no orders or ERRORs, only handled demo candle rate-limit WARNs, sync, learning hub and backups fine; T212 Test agent running (trading check 3) in the afternoon; nothing fixed or deployed |
| 2026-12-28 21:49 | 15:45–21:49: 0.33.0 healthy (up ~54 h), no orders or ERRORs, T212 Test agent ran to the 21:00 close (trading check 0 since), only handled demo candle rate-limit WARNs and one 1 s stream reconnect (19:52), sync, learning hub and backups fine; nothing fixed or deployed |
| 2026-12-29 03:50 | 21:49–03:50: 0.33.0 healthy (up ~2 d), not trading (check 0), no WARN/ERROR lines or orders, sync, learning hub and backups fine; nothing fixed or deployed |
| 2026-12-29 09:51 | 03:50–09:51: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines or orders, T212 Test agent running from the LSE open (check 3), sync, learning hub and backups fine; nothing fixed or deployed |
| 2026-12-29 15:54 | 09:51–15:54: 0.33.0 healthy (up ~3 d), no orders or ERRORs, T212 Test agent running all day (check 3), handled demo candle rate-limit WARNs every 5 min from the 14:30 US open, sync, learning hub and backups fine; nothing fixed or deployed |
| 2026-12-29 21:55 | 15:54–21:55: 0.33.0 healthy (up ~3 d), no orders or ERRORs, T212 Test agent ran until the NYSE close (check 0 at 21:55), handled demo candle rate-limit WARNs every 5 min until 20:25 and brief stream reconnects, sync, learning hub and backups fine; nothing fixed or deployed |

## Log of observations

### 2026-12-05 02:00 UTC — start (Saturday, every market shut)
- 0.17.0 (build 176) up and healthy; MariaDB and Mailpit healthy; trading check: not trading
  (4 accounts).
- Last 2 h: one Trading 212 rate-limit warning (account summary, reset in 0.7 s, handled by
  the limiter), TLS handshake warnings from browsers that don't trust the self-signed
  certificate (noise), the expected REAL_TRADING=on start-up warning. No errors.
- Not ours: the `cactuscontrol-*` containers keep restarting (another project; left alone).
- No trades expected before Monday 2026-12-07 (Europe opens 08:00 UTC, US 14:30 UTC).

### 2026-12-05 02:10 UTC — the Mac's disk is full
- Building the watcher image filled the last of the Mac's disk (154 MB free of 460 GB;
  Docker.raw is 100 GB). Docker Desktop's own storage went read-only: no image can be built
  or pulled until Docker Desktop restarts.
- Cleared the Go build cache (a cache, rebuilt on demand): 10 GB free now.
- The app, MariaDB and Mailpit are still up and healthy, with no write errors in their logs.
  But if the database volume is on the read-only disk too, the app can't save anything.
- Needs the owner: restart Docker Desktop (this restarts every project's containers) and free
  disk space on the Mac.

### 2026-12-05 02:20 UTC — hourly pass
- App, MariaDB, Mailpit healthy; not trading; no warnings or errors in the last 70 min (TLS
  noise aside). Disk 9.9 GB free. Docker Desktop still needs a restart before images build.

### 2026-12-05 03:20 UTC — hourly pass
- Quiet: healthy, not trading, no warnings or errors. Disk 10 GB free. Docker storage still
  read-only, so `make check` (its MariaDB tests need new containers) can't pass: fixes wait.

### 2026-12-05 04:20 UTC — hourly pass
- Quiet: healthy, not trading, no warnings or errors. Disk 10 GB free; Docker storage still
  read-only.

### 2026-12-05 05:20 UTC — hourly pass
- Quiet: healthy, not trading, no warnings or errors. Disk 10 GB free; Docker storage still
  read-only.

### 2026-12-05 06:20 UTC — hourly pass
- Quiet: healthy, not trading, no warnings or errors. Disk 10 GB free; Docker storage still
  read-only.

### 2026-12-05 07:20 UTC — hourly pass
- Quiet: healthy, not trading, no warnings or errors. Disk 10 GB free; Docker storage still
  read-only.

### 2026-12-05 08:20 UTC — hourly pass and 6-hour summary
- Quiet: healthy, not trading, no warnings or errors. Disk 10 GB free; Docker storage still
  read-only.
- Summary 02:00–08:20: markets shut (Saturday), no trades. The app ran without errors for the
  whole period (one T212 rate-limit warning, handled). The Mac's disk filled during the watcher
  image build and Docker Desktop's storage went read-only; 10 GB freed (Go build cache). Nothing
  fixed or deployed: `make check` and the watcher image need Docker Desktop restarted. Three
  improvement candidates noted. Waiting for the owner: free disk space, restart Docker
  Desktop, create the watcher's two tokens.

### 2026-12-05 09:20 UTC — hourly pass
- Quiet: healthy, not trading, no warnings or errors. Docker storage still read-only.
- Free disk fell from 10 GB to 8.5 GB in an hour, not from Docker (its file unchanged at 81 GB
  used) nor from this work; something else on the Mac is writing.

### 2026-12-05 10:20 UTC — hourly pass
- Quiet: healthy, not trading, no warnings or errors. Disk 8.4 GB free (steady this hour);
  Docker storage still read-only.

### 2026-12-05 11:20 UTC — hourly pass
- Quiet: healthy, not trading, no warnings or errors. Disk 8.4 GB free; Docker storage still
  read-only.

### 2026-12-05 12:20 UTC — hourly pass
- Quiet: healthy, not trading, no warnings or errors. Disk 8.4 GB free; Docker storage still
  read-only.

### 2026-12-05 13:20 UTC — hourly pass
- Quiet: healthy, not trading, no warnings or errors. Disk 7.4 GB free (down 1 GB in an hour);
  Docker storage still read-only.

### 2026-12-05 13:40 UTC — Docker Desktop restarted (owner's go)
- The owner freed disk space (36 GB free) and approved a restart. Trading check: not trading.
  Docker Desktop restarted; cactusTrade, MariaDB and Mailpit back healthy within a minute;
  storage writable again. The watcher image builds; its read-only checks work from inside it.

### 2026-12-05 13:50 UTC — make check inside the watcher container
- Two finds, both fixed: the R96 plan described the stop with a word the wording test refuses
  (reworded), and `LiveStats.test.tsx` expected the British date order ("4 Dec") so it failed
  in a US-locale container ("Dec 4"); the assertion now accepts either order. With those,
  every `make check` step passes in the container (Go, MariaDB tests, audit, contracts, web).

### 2026-12-05 14:05 UTC — hourly pass
- Quiet: healthy (up 25 min since the restart), not trading. Only the restart's expected
  REAL_TRADING=on warning and two TLS handshake warnings (candidate 2). No errors. Nothing
  committed or waiting to deploy. Next 6-hour summary is due after 14:20.

### 2026-12-05 14:06 UTC — hourly pass (second look)
- Quiet: healthy, not trading, no errors; reconciliation, history sync, scheduled backup all fine.
  New: every minute since the restart a browser at 172.21.0.1 polls `/system/status` and `/events`
  and gets 401 (a tab with an expired session; candidate 5). Nothing to fix or deploy.

### 2026-12-05 14:07 UTC — hourly pass (third look)
- Same picture: healthy, not trading, no errors; only the 401 polling (candidate 5) and one TLS
  warning. Nothing to fix or deploy. 6-hour summary not yet due (due after 14:20).

### 2026-12-05 15:07 UTC — hourly pass and 6-hour summary
- Quiet: healthy, not trading, no errors. Only the 401 polling (candidate 5) and TLS handshake
  warnings (candidate 2). Backup, history sync fine. Nothing to deploy.
- Summary 08:20–15:07 (full text in `.watcher/summaries/20261205T150708Z.md`): markets shut, no
  trades; Docker Desktop restarted at 13:40 after the owner freed disk; two test fixes committed
  (R96 plan wording, locale-dependent date test); nothing deployed, 0.17.0 (build 176) still
  running. Open: candidates 1–5, none touching a guardrail. Waiting for the owner: the watcher's
  two tokens. No trades expected before Monday 2026-12-07.

### 2026-12-05 16:07 UTC — hourly pass
- Quiet: healthy (up 3 h), not trading, no errors. Only TLS handshake warnings (candidate 2);
  the 401 polling has stopped. Latest app backup 16:00 fine. Nothing to fix or deploy.

### 2026-12-05 16:43 UTC — hourly pass
- The owner (or a deploy) upgraded the app to 0.18.0 (build 200, R96 crypto) at 16:40; healthy,
  not trading, 4 accounts reconciled, no errors. Expected start-up warnings only (REAL_TRADING=on,
  one T212 rate-limit hit on account summary, TLS handshake noise: candidates 1 and 2).
- 16:41: a few unauthenticated calls to `/api/v1/crypto/*` and `/api/v1/agent/start`
  (401 / 404 on GET of POST-only paths), then a logged-in session used the crypto watchlist and
  search (200). Looks like manual poking; no order or agent start went through (401s). Nothing
  to fix or deploy. Next 6-hour summary due after 21:07.

### 2026-12-05 17:12 UTC — hourly pass
- The app was upgraded to 0.19.0 (build 207, R98 dashboard) at 17:11; healthy, not trading,
  4 accounts reconciled, T212 instrument list refreshed, no errors. Only TLS handshake noise
  (candidate 2) and the expected REAL_TRADING=on warning. Nothing to fix or deploy. Next
  6-hour summary due after 21:07.

### 2026-12-05 18:11 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for an hour, not trading, no errors. Only TLS handshake
  noise (candidate 2) and the expected REAL_TRADING=on warning. App backup 18:00 fine. Nothing
  to fix or deploy.

### 2026-12-05 19:12 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 2 h, not trading, no errors. Only TLS handshake noise
  (candidate 2). History sync and app backup 19:00 fine. Nothing to fix or deploy. Next 6-hour
  summary due after 21:07.

### 2026-12-05 20:12 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 3 h, not trading, no errors. Only TLS handshake noise
  (candidate 2). App backup 20:00 fine. Nothing to fix or deploy. Next 6-hour summary due
  after 21:07.

### 2026-12-05 21:12 UTC — hourly pass and 6-hour summary
- Quiet: 0.19.0 (build 207) healthy for 4 h, not trading, no errors. Only TLS handshake noise
  (candidate 2). App backup 21:00 fine. Nothing to fix or deploy.
- Summary 15:07–21:12 (full text in `.watcher/summaries/20261205T211237Z.md`): markets shut, no
  trades; the owner upgraded to 0.18.0 (16:40) and 0.19.0 (17:11); nothing fixed or deployed by
  the watcher. Open: candidates 1–5, none touching a guardrail. Waiting for the owner: the
  watcher's two tokens. No trades expected before Monday 2026-12-07.

### 2026-12-05 22:12 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 5 h, not trading, no errors. Only TLS handshake noise
  (candidate 2). History sync and app backup 22:00 fine. Nothing to fix or deploy. Next 6-hour
  summary due after 03:12.

### 2026-12-05 23:12 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 6 h, not trading, no errors. Only TLS handshake noise
  (candidate 2). App backup 23:00 fine. Nothing to fix or deploy. Next 6-hour summary due
  after 03:12.

### 2026-12-06 00:14 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 7 h, not trading, no warnings or errors (TLS noise gone
  this hour). A logged-in tab polls fine (200). App backup 00:00 and history sync fine. Nothing
  to fix or deploy. Next 6-hour summary due after 03:12.

### 2026-12-06 01:13 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 8 h, not trading, no errors. Only TLS handshake noise
  (candidate 2, five lines). App backup 01:00 fine. Nothing to fix or deploy. Next 6-hour
  summary due after 03:12.

### 2026-12-06 02:13 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 9 h, not trading, no errors. Only TLS handshake noise
  (candidate 2, five lines, every 30 min). App backup 02:00 fine. Nothing to fix or deploy. Next
  6-hour summary due after 03:12.

### 2026-12-06 03:14 UTC — hourly pass and 6-hour summary
- Quiet: 0.19.0 (build 207) healthy for 10 h, not trading, no errors. Only TLS handshake noise
  (candidate 2). App backup 03:00 fine. Nothing to fix or deploy.
- Summary 21:12–03:14 (full text in `.watcher/summaries/20261206T031416Z.md`): markets shut, no
  trades; nothing fixed or deployed; 0.19.0 (build 207) still running. Open: candidates 1–5, none
  touching a guardrail. Waiting for the owner: the watcher's two tokens. No trades expected before
  Monday 2026-12-07.

### 2026-12-06 04:14 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 11 h, not trading, no errors. Only TLS handshake noise
  (candidate 2, six lines). App backup 04:00 fine. Nothing to fix or deploy. Next 6-hour
  summary due after 09:14.

### 2026-12-06 05:15 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 12 h, not trading, no errors. Only TLS handshake noise
  (candidate 2). Candidate 5 seen again: a tab's session expired at 04:09 and it has polled
  `/events` and `/system/status` with 401 every minute since. App backup 05:00 and history sync
  fine. Nothing to deploy. Next 6-hour summary due after 09:14.

### 2026-12-06 06:15 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 13 h, not trading, no errors. One eToro demo stream drop
  at 05:48 (EOF), reconnected in 1 s. TLS handshake noise (candidate 2). Candidate 5 continues: the
  same tab has polled with 401 every minute for 2 h. App backup 06:00 and history sync fine.
  Nothing to deploy. Next 6-hour summary due after 09:14.

### 2026-12-06 07:16 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 14 h, not trading, no errors. One eToro demo stream drop
  at 07:08 (EOF), reconnected in 1 s. TLS handshake noise (candidate 2). Candidate 5 continues:
  the same tab has polled with 401 every minute for 3 h. App backup 07:00 and history sync fine.
  Nothing to deploy. Next 6-hour summary due after 09:14.

### 2026-12-06 08:16 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 15 h, not trading, no errors. One eToro demo stream drop
  at 07:47 (EOF), reconnected in 1 s. TLS handshake noise (candidate 2). Candidate 5 continues:
  the same tab has polled with 401 every minute for 4 h. App backup 08:00 and history sync fine.
  Nothing to deploy. Next 6-hour summary due after 09:14.

### 2026-12-06 09:16 UTC — hourly pass and 6-hour summary
- Quiet: 0.19.0 (build 207) healthy for 16 h, not trading, no errors, no stream drops this hour.
  TLS handshake noise (candidate 2). Candidate 5 continues: the same tab has polled with 401 every
  minute for 5 h. App backup 09:00 and history sync fine. Nothing to deploy.
- Summary 03:14–09:16 (full text in `.watcher/summaries/20261206T091554Z.md`): markets shut, no
  trades; nothing fixed or deployed; 0.19.0 (build 207) still running. Open: candidates 1–5, none
  touching a guardrail. Waiting for the owner: the watcher's two tokens. No trades expected before
  Monday 2026-12-07.

### 2026-12-06 10:16 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 17 h, not trading, no errors, no stream drops. TLS
  handshake noise (candidate 2). Candidate 5 continues: the same tab has polled with 401 every
  minute for 6 h. App backup 10:00 and history sync fine. Nothing to deploy. Next 6-hour summary
  due after 15:16.

### 2026-12-06 11:17 UTC — hourly pass
- Quiet: 0.19.0 (build 207) healthy for 18 h, not trading, no errors, no stream drops. TLS
  handshake noise (candidate 2). Candidate 5 continues (401 polling every minute for 7 h; a
  fresh page load at 11:09 got the login page, the old tab still polls). App backup 11:00 and
  history sync fine. Nothing to deploy. Next 6-hour summary due after 15:16.

### 2026-12-06 12:17 UTC — hourly pass
- Quiet: the app was upgraded to 0.20.0 (build 229) at 12:13 (owner's deploy); healthy, not
  trading, 4 accounts reconciled, T212 instrument list refreshed, no errors. The old tab's 401
  polling is gone (candidate 5 fix is live: the tab now polls with 200 after sign-in). TLS
  handshake noise (candidate 2) and the expected REAL_TRADING=on warning. Nothing to fix or
  deploy. Next 6-hour summary due after 15:16.

### 2026-12-06 13:17 UTC — hourly pass
- Quiet: 0.20.0 (build 229) healthy for 1 h, not trading, no errors, no stream drops. Only the
  start-up REAL_TRADING=on warning and TLS handshake noise (candidate 2). App backup 13:00 fine.
  Nothing to fix or deploy. Next 6-hour summary due after 15:16.

### 2026-12-06 14:17 UTC — hourly pass
- Quiet: 0.20.0 (build 229) healthy for 2 h, not trading, no errors, no stream drops. Only TLS
  handshake noise (candidate 2, six lines). Logged-in tab polls with 200. App backup 14:00 fine.
  Nothing to fix or deploy. Next 6-hour summary due after 15:16.

### 2026-12-06 15:17 UTC — hourly pass and 6-hour summary
- Quiet: the app was upgraded to 0.22.0 (build 264, R100 start/stop all agents) at 15:09 (owner's
  deploy); healthy, not trading, 4 accounts reconciled, T212 list refreshed, no errors. Expected
  start-up warnings (REAL_TRADING=on, one T212 rate-limit hit: candidate 1) and TLS noise
  (candidate 2). One unauthenticated POST /agents/stop-all got 401 at 15:09. App backup 15:00
  fine. Nothing to fix or deploy.
- Summary 09:16–15:17 (full text in `.watcher/summaries/20261206T151745Z.md`): markets shut, no
  trades; owner upgraded to 0.20.0 (12:13) and 0.22.0 (15:09); nothing fixed or deployed by the
  watcher. Open: candidates 1–4, none touching a guardrail. Waiting for the owner: the watcher's
  two tokens. No trades expected before Monday 2026-12-07.

### 2026-12-06 16:18 UTC — hourly pass
- Quiet: 0.22.0 (build 264) healthy for 1 h, not trading (4 accounts), no errors, no stream
  drops. Only TLS handshake noise (candidate 2, 12 lines). App backup 16:00 fine. Nothing to fix
  or deploy. Next 6-hour summary due after 21:17.

### 2026-12-06 17:20 UTC — hourly pass
- The app is 0.23.0 (build 267), up since 16:18 (owner's deploy); healthy, 4 accounts reconciled.
  **Trading check exit 3: the crypto agent is running on the eToro Live Account and the crypto
  session is open until 22:00 UTC**, so no deploy this pass (nothing waiting anyway).
- **Crypto entries are being refused by eToro, on both demo and real.** Between 16:25 and 16:35
  the crypto agent sent 11 open orders (6 on the real account, 5 on demo); each was accepted (200),
  then rejected within ~1-2 s with "manual Trading is disallowed for this instrument type
  (10:CRYPTO)". No position opened, no money moved. Two `order_lookup` 404s (real 16:25, demo
  16:30) in the same bursts. The attempts repeat about every 5 minutes (candidates 6 and 7;
  waiting for the owner). No orders after 16:35 in this window; no other errors.
- TLS handshake noise (candidate 2). App backup 17:00 and history sync fine.

### 2026-12-06 18:19 UTC — hourly pass
- The app is 0.25.0 (build 271), up since 18:02 (owner's deploy); healthy. Trading check exit 3
  (crypto agent running on the live and demo accounts, crypto session open until 22:00 UTC), so no
  deploy; nothing waiting anyway. Since the restart: no errors, no orders sent (only UI reads of
  the crypto pages), only the REAL_TRADING=on warning and TLS noise (candidate 2). The crypto
  rejection from 17:20 (candidate 6) is not seen again in this window. App backup 18:00 fine.
  Next 6-hour summary due after 21:17.

### 2026-12-06 19:20 UTC — hourly pass
- 0.25.0 (build 271) healthy for 1 h 20 min. Trading check exit 3 (crypto agent running on the live
  and demo accounts, session open until 22:00 UTC), so no deploy; nothing waiting anyway.
- **Candidate 6 is still happening:** 8 crypto open orders in the last 70 min (demo 18:25, 18:45,
  18:55, 19:15; real 18:25, 18:30, 18:45, 18:55), each accepted (200) and rejected by eToro within
  1–3 s with "manual Trading is disallowed for this instrument type(10:CRYPTO)". No position, no
  money moved. Two `order_lookup` 404s (real 18:30, demo 18:45; candidate 7). TLS noise
  (candidate 2). App backup 19:00 fine. Next 6-hour summary due after 21:17.

### 2026-12-06 20:20 UTC — hourly pass
- 0.25.0 (build 271) healthy. **Trading check exit 0 now (nothing trading)**; no deploy needed
  (nothing waiting). 19:21–19:57 UTC: 13 real-account crypto open orders (burst 19:50–19:57) and 27
  "disallowed for this instrument type" lines in the window (candidate 6 continues, real and
  demo); two `order_lookup` 404s (real 19:45, 19:55; demo 19:56; candidate 7). No position, no
  money moved, no errors. The owner was in the UI at 19:48 (logged in, viewed agents); the agents
  appear stopped since. TLS noise (candidate 2). App backup 20:00 fine. Next 6-hour summary due
  after 21:17.

### 2026-12-06 21:20 UTC — hourly pass and 6-hour summary
- The app was upgraded to 0.28.0 at 21:01 (owner's deploy); healthy, trading check exit 0 (not
  trading, 3 accounts), no errors, no orders or "disallowed" lines in the last 70 min. Only the
  expected REAL_TRADING=on warning and TLS noise (candidate 2). A logged-in tab polls with 200.
  Backups 21:00 fine. Nothing to fix or deploy.
- Summary 15:17–21:20 (full text in `.watcher/summaries/20261206T212100Z.md`): owner deployed
  0.23.0, 0.25.0, 0.28.0; crypto orders were refused by eToro on real and demo until about 19:57,
  no position or money moved (candidate 6, waiting for the owner); nothing fixed or deployed by
  the watcher.

### 2026-12-06 22:20 UTC — hourly pass
- Quiet: 0.28.0 healthy for 1 h 20 min, trading check exit 0 (not trading, 3 accounts), no errors,
  no orders or "disallowed" lines. Only TLS handshake noise (candidate 2, six lines). App backup
  22:00 fine. Nothing to fix or deploy. Next 6-hour summary due after 03:20.

### 2026-12-06 23:20 UTC — hourly pass
- Quiet: 0.28.0 healthy for 2 h 20 min, no errors, no orders or "disallowed" lines (only UI
  reads). **Trading check exit 3: the eToro Test (demo) agent is running with 1 open position**
  (the owner started it); no deploy needed (nothing waiting). TLS handshake noise (candidate 2,
  six lines). App backup 23:00 fine. Next 6-hour summary due after 03:20.

### 2026-12-07 00:21 UTC — hourly pass
- 0.28.0 healthy for 3 h, no errors. **Trading check exit 3: the eToro Test (demo) agent is running
  with 1 open position**; no deploy needed (nothing waiting). Two demo open orders (23:15, 00:20),
  each accepted, then filled within 2 s, no rejections, no `order_lookup` 404s. Only TLS handshake
  noise (candidate 2, six lines). App backup 00:00 fine. Next 6-hour summary due after 03:20.

### 2026-12-07 01:21 UTC — hourly pass
- 0.28.0 healthy for 4 h, no errors. **Trading check exit 3: the eToro Test (demo) agent is running
  (ASX open until 05:00 UTC)**; no deploy needed (nothing waiting). One demo open order (00:20)
  filled; no rejections, no "disallowed" lines. A tab at 192.168.65.1 polled with 401 every minute
  around 00:11–00:14 (candidate 5, an old tab). TLS handshake noise (candidate 2, six lines). App
  backup 01:00 fine. Next 6-hour summary due after 03:20.

### 2026-12-07 02:2x UTC — hourly pass
- 0.28.0 healthy for 5 h, no errors. **Trading check exit 3: the eToro Test (demo) agent is running
  (ASX open until 05:00 UTC)**; no deploy needed (nothing waiting). No orders and no "disallowed"
  lines this window. One eToro stream drop at 02:01 (EOF, reconnected in 1 s) with two portfolio
  reads (demo and real) failing "unexpected EOF" at the same moment, the same dropped connection.
  A tab at 192.168.65.1 polls with 401 every minute (candidate 5, an old tab). TLS handshake noise
  (candidate 2). App backup 02:00 fine. Next 6-hour summary due after 03:20.

### 2026-12-07 03:22 UTC — hourly pass and 6-hour summary
- 0.28.0 healthy for 6 h, no errors. **Trading check exit 3: the eToro Test (demo) agent is running
  (ASX open until 05:00 UTC)**; no deploy needed (nothing waiting). No orders, no "disallowed"
  lines, no stream drops this window. A tab at 192.168.65.1 still polls with 401 every minute
  (candidate 5, an old tab). TLS handshake noise (candidate 2). App backup 03:00 fine.
- Summary 21:20–03:22 (full text in `.watcher/summaries/20261207T032200Z.md`): demo agent started
  about 23:00, two demo orders filled cleanly; one 1 s stream drop at 02:01; nothing fixed or
  deployed; 0.28.0 still running. Waiting for the owner: candidate 6 and the watcher's two tokens.

### 2026-12-07 04:23 UTC — hourly pass
- Quiet: 0.28.0 healthy for 7 h, no warnings or errors (TLS noise aside), no orders. Trading check
  exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); no deploy needed (nothing
  waiting). Scanner, history sync and app backup 04:00 fine. The old tab at 192.168.65.1 still
  polls `/orders` with 401 every minute (candidate 5, the tab predates the fix). Next 6-hour
  summary due after 09:22.

### 2026-12-07 05:22 UTC — hourly pass
- Quiet: 0.28.0 healthy for 8 h, no errors, no orders, no "disallowed" lines. Trading check exit 0
  (not trading, 3 accounts; ASX session over). One 1 s eToro stream drop at 04:48 (reconnected).
  TLS handshake noise (candidate 2); the old tab at 192.168.65.1 still polls with 401 (candidate 5).
  App backup 05:00 fine. Nothing to fix or deploy. Next 6-hour summary due after 09:22.

### 2026-12-07 06:2x UTC — hourly pass
- Quiet: 0.28.0 healthy for 9 h, trading check exit 0 (not trading, 3 accounts), no errors, no
  orders. Only TLS handshake noise (candidate 2, six lines); the old tab at 192.168.65.1 still polls
  with 401 (candidate 5). App backup 06:00 fine. Nothing to fix or deploy. Next 6-hour summary due
  after 09:22.

### 2026-12-07 07:2x UTC — hourly pass
- Quiet: 0.28.0 healthy for 10 h, trading check exit 0 (not trading, 3 accounts), no errors, no
  orders. Only TLS handshake noise (candidate 2, six lines); the old tab at 192.168.65.1 still polls
  with 401 (candidate 5). History sync and app backup 07:00 fine. Nothing to fix or deploy. Next
  6-hour summary due after 09:22.

### 2026-12-07 08:2x UTC — hourly pass
- 0.28.0 healthy for 11 h, no errors. **Trading check exit 3: the eToro Test (demo) and T212 Test
  agents are running (LSE open until 16:30 UTC)**; no deploy needed (nothing waiting). One demo
  open order at 08:10 (created, sent, accepted, filled in 1.5 s); no rejections. Scanner, history
  sync and app backup 08:00 fine. TLS handshake noise (candidate 2, six lines); the old tab at
  192.168.65.1 still polls with 401 (candidate 5). Next 6-hour summary due after 09:22.

### 2026-12-07 09:24 UTC — hourly pass and 6-hour summary
- 0.28.0 healthy for 12 h, no errors. **Trading check exit 3: eToro Test (demo) and T212 Test agents
  running (LSE open until 16:30 UTC)**; no deploy needed (nothing waiting). No orders this window.
  TLS handshake noise (candidate 2, four lines); the old tab at 192.168.65.1 still polls with 401
  (candidate 5). History sync, scanner, T212 list refresh and app backup 09:00 fine.
- Summary 03:22–09:24 (full text in `.watcher/summaries/20261207T092400Z.md`): demo agents running
  from 08:00, one demo order filled cleanly; one 1 s stream drop at 04:48; nothing fixed or
  deployed. Waiting for the owner: candidate 6 and the watcher's two tokens.

### 2026-12-07 10:2x UTC — hourly pass
- Quiet: 0.28.0 healthy for 13 h, no errors, no orders. Trading check exit 3 (eToro Test demo and
  T212 Test agents running, LSE open until 16:30 UTC); no deploy needed (nothing waiting). Only TLS
  handshake noise (candidate 2, five lines); the old tab at 192.168.65.1 still polls with 401
  (candidate 5). Scanner, history sync and app backup 10:00 fine.

### 2026-12-07 15:25 UTC — hourly pass and 6-hour summary
- 0.28.0 healthy for 18 h. **Trading check exit 3: eToro Test (demo) has 6 open positions and a
  T212 Test order is still in flight**; no deploy needed (nothing waiting). A busy window, 14:30–14:45:
  7 real-account open orders, 1 cancel, then about 20 real close orders 14:41–14:44 right after an
  agent tick was cancelled (a person probably stopped or flattened). Five closes were followed by
  `close_order_info` 404 (candidate 9). T212: order 371b3399… is gone at the broker; every poll and
  the cancel get 404 from 14:35 and the supervisor logs an error each pass (candidate 8). Agent state
  read timed out twice (14:34, 14:39; treated as stopped, fails closed; candidate 10). `order_lookup`
  404s on real and demo (candidate 7), candles rate limits (retry 4–48 s), one mail send timeout,
  TLS noise (candidate 2). No other errors. Nothing was changed: all of it touches order flow.
- Summary 09:24–15:25 (full text in `.watcher/summaries/20261207T152500Z.md`): see the bullets
  above; nothing fixed or deployed; 0.28.0 still running.

### 2026-12-07 20:25 UTC — hourly pass
- 0.28.0 healthy for 23 h, no ERROR lines. **Trading check exit 3: eToro Test (demo) agent running
  with 13 open positions, T212 Test has 2 orders in flight**; no deploy needed (nothing waiting).
  Candidate 10 is recurring: `readAgentState` "context deadline exceeded" on demo at 19:39, 19:44,
  19:54, 20:04 (tick cancelled, treated as stopped, fails closed). Candidate 8 continues: T212 order
  and cancel 404s 19:52–19:55. Demo `order_lookup` 404s 19:53, 20:05, 20:15 (candidate 7). Candles
  and search rate limits (retry 8–52 s) on demo, handled. TLS noise (candidate 2). Nothing changed:
  all of it touches order flow or needs the owner's view. Next 6-hour summary due after 21:25.

### 2026-12-07 21:26 UTC — hourly pass and 6-hour summary
- 0.28.0 healthy for 24 h, no ERROR lines. **Trading check exit 3: eToro Test (demo) agent running
  with 1 open position**; no deploy needed (nothing waiting). 17 WARN lines in 70 min: demo
  `order_lookup` 404s 20:26, 20:26, 20:45 (candidate 7); demo `close_order_info` 404 x3 at 20:55 with
  two "supervisor pass had errors" (candidate 9); T212 order 404 x4 at 20:55 (candidate 8); one candles
  rate limit (45 s, handled); TLS noise (candidate 2). Logged-in tab polls with 200. App backup 21:00
  fine. Nothing changed: all of it touches order flow.
- Summary 15:25–21:26 (full text in `.watcher/summaries/20261207T212600Z.md`): demo agent busy, no
  ERRORs; candidates 7–10 recurring; nothing fixed or deployed; 0.28.0 still running. Waiting for the
  owner: candidate 6 and the watcher's two tokens.

### 2026-12-07 22:26 UTC — hourly pass
- Quiet: 0.28.0 healthy for 25 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro
  Test demo agent running, 1 open position); no deploy needed (nothing waiting). Only TLS handshake
  noise (candidate 2, six lines) and one 1 s eToro stream drop at 22:15 (reconnected). App backup
  22:00 fine. Next 6-hour summary due after 03:26.

### 2026-12-08 01:2x UTC — hourly pass
- 0.28.0 healthy for 28 h, no ERROR lines. **Trading check exit 3: the eToro Live Account agent is
  running (ASX open until 05:00 UTC) and eToro Test (demo) has 2 open positions**; no deploy needed
  (nothing waiting). One "eToro REAL-MONEY account change" warn at 01:10 with order lines around it
  (the expected audit warning for a real-account order). No `order_lookup`/`close_order_info` 404s,
  no rate limits. TLS handshake noise (candidate 2, eight lines). App backup 01:00 fine. Nothing
  changed. Next 6-hour summary due after 03:26.

### 2026-12-08 02:27 UTC — hourly pass
- 0.28.0 healthy for 29 h, no ERROR lines. **Trading check exit 3: eToro Live Account agent running
  (ASX open until 05:00 UTC), eToro Test (demo) has 1 open position**; no deploy needed (nothing
  waiting). One real-account open order at 01:40 (created, sent, accepted, filled in 1.2 s; the
  expected REAL-MONEY audit warn). One 1 s stream drop at 02:01 with two portfolio reads (real and
  demo) failing "unexpected EOF" at the same moment (same dropped connection, as on 12-07). Tab
  session ended at 01:23 (401s once, then the sign-in page: candidate 5 fix works). No 404s, no
  rate limits. History sync, scanner and app backup 02:00 fine. Nothing changed. Next 6-hour
  summary due after 03:26.

### 2026-12-08 03:27 UTC — hourly pass and 6-hour summary
- 0.28.0 healthy for 30 h, no WARN or ERROR lines in the last 70 min except the real-order audit
  warn. **Trading check exit 3: eToro Live Account and eToro Test (demo) agents each running with 1
  open position (ASX open until 05:00 UTC)**; no deploy needed (nothing waiting). One real-account
  open order at 03:20 (created, sent, accepted, filled in 1.2 s). No 404s, no rate limits, no TLS
  noise this hour. Scanner, history sync and app backup 03:00 fine. Nothing changed.
- Summary 21:26–03:27 (full text in `.watcher/summaries/20261208T032700Z.md`): 0.28.0 healthy, live
  and demo agents ran in the ASX session, two real orders filled cleanly, one 1 s stream drop at
  02:01; nothing fixed or deployed. Waiting for the owner: candidate 6 and the watcher's two tokens.

### 2026-12-08 04:27 UTC — hourly pass
- 0.28.0 healthy for 31 h, no ERROR lines. **Trading check exit 3: eToro Live Account and eToro Test
  (demo) agents each running with 2 open positions (ASX open until 05:00 UTC)**; no deploy needed
  (nothing waiting). Two real-account open orders (04:00, 04:15) and one demo order (03:50), all
  accepted and filled in about 1–2 s (expected REAL-MONEY audit warns). One 1 s stream drop at 03:56
  with two portfolio reads (real and demo) "unexpected EOF" at 03:57 (same dropped connection). No
  404s, no rate limits, no TLS noise. Scanner, history sync and app backup 04:00 fine. Nothing
  changed. Next 6-hour summary due after 09:27.

### 2026-12-08 05:28 UTC — hourly pass
- 0.28.0 healthy for 32 h, no ERROR lines. **Trading check exit 3: eToro Live Account and eToro Test
  (demo) agents each running with 1 open position**; no deploy needed (nothing waiting). One real
  close at 04:50 (expected REAL-MONEY audit warn), followed by `close_order_info` 404 and one
  "supervisor pass had errors" (candidate 9, order flow, left alone). Backup 05:00 fine. Nothing
  changed. Next 6-hour summary due after 09:27.

### 2026-12-08 06:2x UTC — hourly pass
- Quiet: 0.28.0 healthy for 33 h, no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live
  Account and eToro Test demo each running with 1 open position); no deploy needed (nothing
  waiting). After-close learning 05:36 and history sync fine; app backup 06:00 fine. Nothing changed.
  Next 6-hour summary due after 09:27.

### 2026-12-08 07:2x UTC — hourly pass
- Quiet: 0.28.0 healthy for 34 h, no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live
  Account and eToro Test demo each running with 1 open position); no deploy needed (nothing
  waiting). App backup 07:00 fine. Nothing changed. Next 6-hour summary due after 09:27.

### 2026-12-08 08:2x UTC — hourly pass
- 0.28.0 healthy for 35 h, no WARN or ERROR lines apart from the real-order audit warn. **Trading
  check exit 3: eToro Live Account agent running with 2 open positions, eToro Test demo with 1, T212
  Test agent running (LSE open until 16:30 UTC)**; no deploy needed (nothing waiting). One real
  open order at 08:05 (created, sent, accepted, filled in 1.2 s). No 404s, no rate limits, no TLS
  noise. Scanner, history sync and app backup 08:00 fine. Nothing changed. Next 6-hour summary due
  after 09:27.

### 2026-12-08 09:29 UTC — hourly pass and 6-hour summary
- Quiet: 0.28.0 healthy for 36 h, no WARN or ERROR lines in the last 70 min, no orders. **Trading
  check exit 3: eToro Live Account agent running with 2 open positions, eToro Test demo with 1, T212
  Test agent running (LSE open until 16:30 UTC)**; no deploy needed (nothing waiting). Scanner,
  history sync, T212 list refresh and app backup 09:00 fine. Nothing changed.
- Summary 03:27–09:29 (full text in `.watcher/summaries/20261208T092924Z.md`): live and demo agents
  traded the ASX and LSE sessions, orders filled in 1–2 s, one `close_order_info` 404 (candidate 9),
  one 1 s stream drop; nothing fixed or deployed. Waiting for the owner: candidate 6 and the
  watcher's two tokens.

### 2026-12-08 10:2x UTC — hourly pass
- 0.28.0 healthy for 37 h, no ERROR lines. **Trading check exit 3: eToro Live Account agent running
  with 2 open positions, eToro Test demo with 1, T212 Test agent running (LSE open until 16:30
  UTC)**; no deploy needed (nothing waiting). One real open order at 09:45 (created, sent, accepted,
  filled in 1.2 s). One 1 s demo stream drop at 09:47. TLS handshake noise at 09:31 when a tab
  signed in (candidate 2). Scanner, history sync and app backup 10:00 fine. Nothing changed. Next
  6-hour summary due after 15:29.

### 2026-12-08 11:2x UTC — hourly pass
- Quiet: 0.28.0 healthy for 38 h, no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live
  Account agent running with 2 open positions, eToro Test demo with 1, T212 Test agent running, LSE
  open until 16:30 UTC); no deploy needed (nothing waiting). Scanner, history sync and app backup
  11:00 fine. Nothing changed. Next 6-hour summary due after 15:29.

### 2026-12-08 12:3x UTC — hourly pass
- 0.28.0 healthy for 39 h, no ERROR lines. **Trading check exit 3: eToro Live Account agent running
  with 3 open positions, eToro Test demo with 1, T212 Test agent running (LSE open until 16:30
  UTC)**; no deploy needed (nothing waiting). One real open order at 12:25 (expected REAL-MONEY
  audit warn). Two demo `order_lookup` 404s at 11:35 (candidate 7). App backup 12:00 fine. Nothing
  changed. Next 6-hour summary due after 15:29.

### 2026-12-08 13:2x UTC — hourly pass
- Quiet: 0.28.0 healthy for 40 h, no ERROR lines, one WARN (the audit warn below). Trading check exit 3
  (eToro Live Account agent running with 2 open positions, eToro Test demo with 1, T212 Test agent
  running, LSE open until 16:30 UTC); no deploy needed (nothing waiting). One real open order at
  12:25 (accepted, filled in 1.2 s; the expected REAL-MONEY audit warn, the only WARN). Scanner, history sync, mail and app backup 13:00 fine.
  Nothing changed. Next 6-hour summary due after 15:29.

### 2026-12-08 14:3x UTC — hourly pass
- 0.28.0 healthy for 41 h, no ERROR lines. **Trading check exit 3: eToro Live Account agent running
  with 3 open positions, eToro Test demo with 2, T212 Test agent running (LSE open until 16:30
  UTC)**; no deploy needed (nothing waiting). Real open order 14:25 filled in 1.5 s. **New: a real
  open order at 14:30 was accepted, then rejected by eToro: "Min pip validation failure - stop loss
  less than a min pip away" (StopRate 316.2279, ValidRate 315.7999)**: nothing opened, no money moved
  (candidate 11). Demo recovered-close at 14:30 filled (P&L +$133.66) with a `close_order_info` 404
  (candidate 9); demo `order_lookup` 404 at 14:30 (candidate 7); one T212 rate limit (handled).
  History sync, scanner and app backup 14:00 fine. Nothing changed (order flow). Next 6-hour summary
  due after 15:29.

### 2026-12-08 15:31 UTC — hourly pass and 6-hour summary
- 0.28.0 healthy for 43 h, no ERROR lines. **Trading check exit 3: eToro Live Account agent running
  with 7 open positions, eToro Test demo with 5, T212 Test agent running (LSE open until 16:30
  UTC)**; no deploy needed (nothing waiting). Many real open orders 14:25–15:28, all filled except
  the 14:30 min-pip rejection already noted (candidate 11). Candidate 10 recurred every ~5 min
  (live 14:34, 14:59, 15:04, 15:09, 15:24, 15:29; demo 14:39, 14:44, 15:19): tick cancelled, treated
  as stopped, fails closed. Demo `order_lookup` 404s 14:30, 14:42, 15:30 and real x3 at 15:00
  (candidate 7); demo `close_order_info` 404 14:30 (candidate 9); candle rate limits handled.
  Nothing changed (order flow).
- Summary 09:29–15:31 (full text in `.watcher/summaries/20261208T153130Z.md`): agents traded LSE,
  orders filled in 1–2 s apart from one min-pip rejection; nothing fixed or deployed. Waiting for the
  owner: candidates 6 and 11 and the watcher's two tokens.

### 2026-12-08 16:3x UTC — hourly pass
- 0.28.0 healthy for 44 h, no ERROR lines. **Trading check exit 3: eToro Live Account agent running
  with 6 open positions, eToro Test demo with 6, T212 Test agent running (NYSE open until 21:00
  UTC)**; no deploy needed (nothing waiting). Real open orders 15:25, 15:28, 16:02, 16:18 (audit
  warns). Candidate 10 again (live 15:24, 15:29; demo 16:24); `order_lookup` 404 demo 15:30, real
  16:18 (candidate 7); `close_order_info` 404 demo 16:25 (candidate 9). **Market-data rate limits
  (candles, rates, search; retry 6–56 s) now fire every few minutes on live and demo, about 45 lines
  this hour** (candidate 12). Nothing changed (order flow / needs a look at request volume). Next
  6-hour summary due after 21:31.

### 2026-12-08 17:3x UTC — hourly pass
- 0.28.0 healthy for 45 h, no ERROR lines, no orders this window. **Trading check exit 3: eToro Live
  Account agent running with 4 open positions, eToro Test demo with 5, T212 Test agent running (NYSE
  open until 21:00 UTC)**; no deploy needed (nothing waiting). Candidate 12 is steady: candles
  rate limits (retry 10–56 s) on live and demo at the same second every 5 min (16:45, 16:50 … 17:30)
  plus live again a minute later, so the two accounts look to share one quota. Candidate 10 at 16:24
  (demo) and 16:39 (live); candidate 9 `close_order_info` 404 demo 16:25. Nothing changed (order flow
  / needs a look at request volume). Next 6-hour summary due after 21:31.

### 2026-12-08 18:3x UTC — hourly pass
- 0.28.0 healthy for 46 h, no ERROR lines, no orders, no 404s, no candidate 10 this window. **Trading
  check exit 3: eToro Live Account agent running with 3 open positions, eToro Test demo with 5, T212
  Test agent running (NYSE open until 21:00 UTC)**; no deploy needed (nothing waiting). The only
  WARNs are candidate 12: candles rate limits (retry 42–56 s) on live and demo at the same second
  every 5 min, plus live again a minute later; the scanner runs, history sync and app backup 18:00
  are fine. Nothing changed (order flow / request volume). Next 6-hour summary due after 21:31.

### 2026-12-08 19:3x UTC — hourly pass
- Quiet: 0.28.0 healthy for 47 h, no ERROR lines, no orders, no 404s, no candidate 10. **Trading check
  exit 3: eToro Live Account agent running with 3 open positions, eToro Test demo with 4, T212 Test
  agent running (NYSE open until 21:00 UTC)**; no deploy needed (nothing waiting). Only WARNs are
  candidate 12 (candles rate limits, live and demo at the same second every 5 min, retry 46–57 s).
  Scanner, history sync, mail and app backup 19:00 fine. Nothing changed. Next 6-hour summary due
  after 21:31.

### 2026-12-08 20:3x UTC — hourly pass
- Quiet: 0.28.0 healthy for 48 h, no ERROR lines, no orders, no 404s, no candidate 10. **Trading
  check exit 3: eToro Live Account agent running with 3 open positions, eToro Test demo with 4, T212
  Test agent running (NYSE open until 21:00 UTC)**; no deploy needed (nothing waiting). Only WARNs:
  candidate 12 (candles rate limits, same pattern every 5 min), one 1 s stream drop at 19:52, TLS
  noise at 20:30 (candidate 2). Scanner and app backup 20:00 fine. Nothing changed. Next 6-hour
  summary due after 21:31.

### 2026-12-08 21:33 UTC — hourly pass and 6-hour summary
- 0.28.0 healthy for 49 h, no ERROR lines. **Trading check exit 3: eToro Live Account agent running
  with 1 open position**; no deploy needed (nothing waiting). 20:55 demo flatten: four closes, each
  followed by `close_order_info` 404 and one "supervisor pass had errors" (candidate 9), all filled
  by 20:55:12. Three candle rate limits at 20:25–20:26 (candidate 12, handled). TLS noise at 20:30
  when a tab signed in (candidate 2). Scanner, history sync and app backup 21:00 fine. Nothing changed.
- Summary 15:31–21:33 (full text in `.watcher/summaries/20261208T213343Z.md`): agents traded the NYSE
  session, orders filled in 1–2 s, nothing fixed or deployed; 0.28.0 still running. Waiting for the
  owner: candidates 6 and 11 and the watcher's two tokens.

### 2026-12-08 22:3x UTC — hourly pass
- The app was upgraded to 0.29.0 (build 318, R108) at 22:00 (owner's deploy); healthy, 3 accounts
  reconciled, no ERROR lines, no orders. **Trading check exit 3: eToro Live Account agent running
  with 1 open position**; no deploy needed (nothing waiting). New WARN: `research run refused ...
  ran less than 10 minutes ago: conflict` on the live account at 22:05 and 22:10 (candidate 13).
  Candidates 9, 10, 12 not seen this window. TLS noise at 22:30 (candidate 2). Nothing changed.
  Next 6-hour summary due after 03:33.

### 2026-12-08 23:3x UTC — hourly pass
- 0.29.0 (build 318) healthy for 2 h, no ERROR lines. **Trading check exit 3: eToro Live Account and
  eToro Test (demo) agents running (ASX open until 05:00 UTC)**; no deploy needed (nothing waiting).
  One real close at 23:00 (audit warn) followed by `close_order_info` 404 and one "supervisor pass
  had errors" (candidate 9). Candidate 13 not seen this window. TLS noise at 22:30, 22:35, 23:06,
  23:07 when tabs signed in (candidate 2). App backup 23:00 fine. Nothing changed. Next 6-hour
  summary due after 03:33.

### 2026-12-09 02:3x UTC — hourly pass
- Quiet: 0.29.0 healthy for 5 h, no ERROR lines, no orders, no 404s, no candidates 9, 10, 12 or 13.
  Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00
  UTC); no deploy needed (nothing waiting). Only WARNs: four TLS handshake lines (candidate 2).
  Scanner and app backup 02:00 fine. Nothing changed. Next 6-hour summary due after 03:33.

### 2026-12-09 03:35 UTC — hourly pass and 6-hour summary
- Quiet: 0.29.0 healthy for 5.5 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro
  Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); no deploy needed
  (nothing waiting). Only WARNs: two TLS handshake pairs at 02:36 and 03:06 (candidate 2). Scanner
  and app backup 03:00 fine. Nothing changed.
- Summary 21:33–03:35 (full text in `.watcher/summaries/20261209T033516Z.md`): ASX session traded by
  live and demo agents, one real close with a `close_order_info` 404 (candidate 9); nothing fixed or
  deployed; 0.29.0 still running. Waiting for the owner: candidates 6 and 11 and the watcher's two
  tokens.

### 2026-12-09 04:3x UTC — hourly pass
- Quiet: 0.29.0 healthy for 7 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Live
  Account and eToro Test demo agents running, ASX open until 05:00 UTC); no deploy needed (nothing
  waiting). Only WARNs: two TLS handshake pairs at 03:36 and 04:06 (candidate 2). Scanner and app
  backup 04:00 fine. Nothing changed. Next 6-hour summary due after 09:35.

### 2026-12-09 05:3x UTC — hourly pass
- The app was upgraded to 0.30.0 (build 324, R109) at 05:18 (owner's deploy); healthy, 3 accounts
  reconciled, T212 list refreshed, no ERROR lines, no orders, no 404s. **Trading check exit 0 (not
  trading, 3 accounts; ASX session over).** Live agent paused after the restart as designed (a
  real-money agent never resumes by itself, OD26); demo agents running. Only WARNs: the expected
  REAL_TRADING=on warning and one TLS handshake pair at 05:19 (candidate 2). After-close learning
  05:33, history sync and app backup 05:00 fine. Nothing to fix or deploy. Next 6-hour summary due
  after 09:35.

### 2026-12-09 07:1x UTC — hourly pass
- Quiet: 0.30.0 healthy for 2 h, trading check exit 0 (not trading, 3 accounts), no ERROR lines, no
  orders, no 404s. Only WARNs: TLS handshake pairs at 06:36 and 07:06 (candidate 2) and one 1 s eToro
  stream drop at 06:37 (reconnected). App backup 07:00 fine. Nothing to fix or deploy. Next 6-hour
  summary due after 09:35.

### 2026-12-09 08:3x UTC — hourly pass
- Quiet: 0.30.0 healthy for 3 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Test
  demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed (nothing waiting).
  Only WARNs: TLS handshake pairs at 07:36, 08:06, 08:31, 08:36 (candidate 2). App backup 08:00 fine.
  Nothing changed. Next 6-hour summary due after 09:35.

### 2026-12-09 09:37 UTC — hourly pass and 6-hour summary
- Quiet: 0.30.0 healthy for 4 h 20 min, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro
  Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed (nothing
  waiting). Only WARNs: TLS handshake pairs at 08:31, 08:36, 09:06, 09:36 (candidate 2) and one
  stream drop at 08:37 with real and demo portfolio reads "unexpected EOF" at the same moment (same
  dropped connection). Scanner and app backup 09:00 fine. Nothing changed.
- Summary 03:35–09:37 (full text in `.watcher/summaries/20261209T093656Z.md`): 0.30.0 healthy, no
  orders, nothing fixed or deployed. Waiting for the owner: candidates 6 and 11 and the watcher's two
  tokens.

### 2026-12-09 10:3x UTC — hourly pass
- Quiet: 0.30.0 healthy for 5 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed
  (nothing waiting). Only WARNs: three TLS handshake lines at 10:05 and 10:36 (candidate 2). App backup
  10:00 fine. Nothing changed. Next 6-hour summary due after 15:37.

### 2026-12-09 11:3x UTC — hourly pass
- Quiet: 0.30.0 healthy for 6 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed
  (nothing waiting). Only WARNs: eight TLS handshake lines at 10:36, 11:06, 11:09, 11:36 (candidate 2).
  Scanner runs fine; app backup 11:00 fine. Nothing changed. Next 6-hour summary due after 15:37.

### 2026-12-09 12:3x UTC — hourly pass
- Quiet: 0.30.0 healthy for 7 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed
  (nothing waiting). Only WARNs: six TLS handshake lines at 11:36, 12:06, 12:36 (candidate 2). Scanner
  runs fine; app backup 12:00 fine. Nothing changed. Next 6-hour summary due after 15:37.

### 2026-12-09 13:3x UTC — hourly pass
- Quiet: 0.30.0 healthy for 8 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed
  (nothing waiting). Only WARNs: eight TLS handshake lines at 12:36, 13:06, 13:34, 13:36 (candidate 2).
  Scanner runs fine; app backup 13:00 fine. Nothing changed. Next 6-hour summary due after 15:37.

### 2026-12-09 14:3x UTC — hourly pass
- 0.30.0 healthy for 9 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed
  (nothing waiting). WARNs: eight TLS handshake lines (candidate 2) and nine candle rate limits at
  14:30–14:36 on live and demo (retry 50–55 s, handled; candidate 12 again at the US open). App backup
  14:00 fine. Nothing changed. Next 6-hour summary due after 15:37.

### 2026-12-09 15:39 UTC — hourly pass and 6-hour summary
- 0.30.0 healthy for 10 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed
  (nothing waiting). WARNs: candle rate limits on live and demo every 5 min since 14:30 (retry 50–55 s,
  handled; candidate 12) and TLS handshake pairs at 14:36, 15:06, 15:36 (candidate 2). App backup 15:00
  fine. Nothing changed.
- Summary 09:37–15:39 (full text in `.watcher/summaries/20261209T153902Z.md`): 0.30.0 healthy, no
  orders, nothing fixed or deployed. Waiting for the owner: candidates 6 and 11 and the watcher's two
  tokens.

### 2026-12-09 16:4x UTC — hourly pass
- Quiet: 0.30.0 healthy for 11 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); no deploy needed
  (nothing waiting). Only WARNs: candle rate limits on live and demo every 5 min (retry 50–55 s,
  handled; candidate 12) and TLS handshake pairs at 15:36, 16:06, 16:36 (candidate 2). Scanner, history
  sync and app backup 16:00 fine. Nothing changed. Next 6-hour summary due after 21:39.

### 2026-12-09 17:4x UTC — hourly pass
- Quiet: 0.30.0 healthy for 12 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); no deploy needed
  (nothing waiting). Only WARNs: candle rate limits on live and demo every 5 min (retry 52–55 s,
  handled; candidate 12), one 1 s stream drop at 16:40, TLS handshake pairs at 16:36, 17:06, 17:36
  (candidate 2). App backup 17:00 fine. Nothing changed. Next 6-hour summary due after 21:39.

### 2026-12-09 18:4x UTC — hourly pass
- The app was upgraded to 0.31.0 (build 339) at 18:29 (owner's deploy); healthy, no ERROR lines, no
  orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, NYSE
  open until 21:00 UTC); no deploy needed (nothing waiting). Only WARNs: the expected REAL_TRADING=on
  warning, candle rate limits on live and demo at 18:35 (retry 41–51 s, handled; candidate 12) and TLS
  handshake pairs at 18:30 and 18:36 (candidate 2). Backups 18:00 and 18:28 fine. Nothing changed.
  Next 6-hour summary due after 21:39.

### 2026-12-09 19:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 1 h, no ERROR lines, no orders seen as WARN, no 404s. Trading check exit 3
  (eToro Live Account, eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); no
  deploy needed (nothing waiting). Only WARNs: candle rate limits on live and demo every 5 min (retry
  39–55 s, handled; candidate 12), `costs` quota hits (retry 1 s, handled, 19:16–19:32), and TLS
  handshake pairs (candidate 2). App backup 19:00 fine. Nothing changed. Next 6-hour summary due after
  21:39.

### 2026-12-09 20:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 2 h, no ERROR lines, no orders, no 404s. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); no deploy needed
  (nothing waiting). 60 WARNs, all rate limits (`costs` quota, retry 1 s; candles, candidate 12),
  handled. App backup 20:00 fine. Nothing changed. Next 6-hour summary due after 21:39.

### 2026-12-09 21:41 UTC — hourly pass and 6-hour summary
- Quiet: 0.31.0 healthy for 3 h, no ERROR lines, no orders, no 404s. **Trading check exit 3: the eToro
  Test (demo) crypto agent is running, crypto session open until 22:00 UTC**; no deploy needed (nothing
  waiting). WARNs: candle rate limits on demo at 20:35, 20:40, 20:45 (retry 39–40 s, candidate 12), one
  1 s stream drop at 21:05, TLS handshake pairs at 20:36, 21:06, 21:36 (candidate 2). History sync and
  app backup 21:00 fine. Nothing changed.
- Summary 15:39–21:41 (full text in `.watcher/summaries/20261209T214111Z.md`): 0.31.0 healthy, agents
  in the NYSE session, no orders or ERRORs in the last hour, rate limits handled; nothing fixed or
  deployed. Waiting for the owner: candidates 6 and 11 and the watcher's two tokens.

### 2026-12-09 22:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 4 h, no ERROR lines, no orders, no 404s, no rate limits. Trading check
  exit 0 (not trading, 3 accounts; sessions over). Only WARNs: TLS handshake pair at 21:36
  (candidate 2); one tab's session ended at 21:49 (401 once, then sign-in page). Research runs, learning
  hub, history sync, statements mail and app backup 22:00 fine. Nothing changed, nothing to deploy.
  Next 6-hour summary due after 03:41.

### 2026-12-09 23:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 5 h, no ERROR lines, no orders, no 404s, no rate limits. Trading check
  exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); no deploy
  needed (nothing waiting). One 1 s demo stream drop at 22:54 (reconnected). Scanner, history sync,
  mail and app backup 23:00 fine. Nothing changed. Next 6-hour summary due after 03:41.

### 2026-12-10 00:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 6 h, no WARN or ERROR lines at all, no orders, no 404s, no rate limits.
  Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00
  UTC); no deploy needed (nothing waiting). Scanner, history sync, learning hub, mail and app backup
  00:00 fine. Nothing changed. Next 6-hour summary due after 03:41.

### 2026-12-10 01:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 7 h, no WARN or ERROR lines at all, no orders, no 404s, no rate limits.
  Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00
  UTC); no deploy needed (nothing waiting). Scanner, history sync, learning hub and app backup 01:00
  fine. Nothing changed. Next 6-hour summary due after 03:41.

### 2026-12-10 02:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 8 h, no ERROR lines, no orders, no 404s, no rate limits. Trading check
  exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); no deploy
  needed (nothing waiting). One 1 s stream drop at 02:01 with two portfolio reads (real and demo)
  "unexpected EOF" at the same moment (same dropped connection, as on 12-07 and 12-08). Scanner,
  history sync, learning hub and app backup 02:00 fine. Nothing changed. Next 6-hour summary due
  after 03:41.

### 2026-12-10 03:43 UTC — hourly pass and 6-hour summary
- Quiet: 0.31.0 healthy for 9 h, no ERROR lines, no orders, no 404s, no rate limits. Trading check
  exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); no deploy
  needed (nothing waiting). Only WARNs: real and demo portfolio reads "unexpected EOF" together at 03:38
  (one dropped connection, as before). Scanner, history sync, learning hub and app backup 03:00 fine.
  Nothing changed.
- Summary 21:41–03:43 (full text in `.watcher/summaries/20261210T034300Z.md`): 0.31.0 healthy, live
  and demo agents in the ASX session, no orders or ERRORs, one 1 s stream drop at 22:54; nothing fixed
  or deployed. Waiting for the owner: candidates 6 and 11 and the watcher's two tokens.

### 2026-12-10 04:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 10 h, no ERROR lines, no orders, no 404s, no rate limits, no new WARNs
  (the 03:38 portfolio "unexpected EOF" pair was already noted). Trading check exit 3 (eToro Live
  Account and eToro Test demo agents running, ASX open until 05:00 UTC); no deploy needed (nothing
  waiting). Scanner, history sync, learning hub and app backup 04:00 fine. Nothing changed. Next
  6-hour summary due after 09:43.

### 2026-12-10 05:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 11 h, no ERROR lines, no orders, no 404s, no rate limits. Trading check
  exit 3 (eToro Test demo crypto agent running, crypto session open until 22:00 UTC); no deploy
  needed (nothing waiting). One WARN: a 1 s demo stream drop at 05:10 (reconnected). Scanner,
  history sync, learning hub, after-close learning and app backup 05:00 fine. Nothing changed. Next
  6-hour summary due after 09:43.

### 2026-12-10 06:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 12 h, no WARN or ERROR lines at all, no orders, no 404s, no rate limits.
  Trading check exit 3 (eToro Test demo crypto agent running, crypto session open until 22:00 UTC);
  no deploy needed (nothing waiting). Scanner, history sync, T212 list refresh, learning hub and app
  backup 06:00 fine. Nothing changed. Next 6-hour summary due after 09:43.

### 2026-12-10 07:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 13 h, no WARN or ERROR lines, no orders, no 404s, no rate limits. Trading
  check exit 3 (eToro Test demo crypto agent running, crypto session open until 22:00 UTC); no deploy
  needed (nothing waiting). History sync, learning hub and app backup 07:00 fine. Nothing changed.
  Next 6-hour summary due after 09:43.

### 2026-12-10 08:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 14 h, no WARN or ERROR lines, no orders, no 404s, no rate limits. Trading
  check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until
  16:30 UTC); no deploy needed (nothing waiting). Scanner, history sync, learning hub and app backup
  08:00 fine. Nothing changed. Next 6-hour summary due after 09:43.

### 2026-12-10 09:45 UTC — hourly pass and 6-hour summary
- Quiet: 0.31.0 healthy for 15 h, no WARN or ERROR lines, no orders, no 404s, no rate limits. Trading
  check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30
  UTC); no deploy needed (nothing waiting). Scanner, history sync, learning hub and app backup 09:00
  fine. Nothing changed.
- Summary 03:43–09:45 (full text in `.watcher/summaries/20261210T094502Z.md`): 0.31.0 healthy, agents
  ran in ASX then LSE, no orders or ERRORs, one 1 s demo stream drop at 05:10; nothing fixed or
  deployed. Waiting for the owner: candidates 6 and 11 and the watcher's two tokens.

### 2026-12-10 10:45 UTC — hourly pass
- Quiet: 0.31.0 healthy for 16 h, no WARN or ERROR lines, no orders, no 404s, no rate limits. Trading
  check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30
  UTC); no deploy needed (nothing waiting). Scanner, history sync, learning hub and app backup 10:00
  fine. Nothing changed. Next 6-hour summary due after 15:45.

### 2026-12-10 11:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 17 h, no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed
  (nothing waiting). App backup 11:00 fine. Nothing changed. Next 6-hour summary due after 15:45.

### 2026-12-10 12:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 18 h, no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed
  (nothing waiting). Scanner, history sync, mail and app backup 12:00 fine. Nothing changed. Next
  6-hour summary due after 15:45.

### 2026-12-10 13:4x UTC — hourly pass
- Quiet: 0.31.0 healthy for 19 h, no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live
  Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed
  (nothing waiting). Scanner, history sync, learning hub and app backup 13:00 fine. Nothing changed.
  Next 6-hour summary due after 15:45.

### 2026-12-10 14:4x UTC — hourly pass
- 0.31.0 healthy for 20 h, no ERROR lines, no orders. Trading check exit 3 (eToro Live Account, eToro
  Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed (nothing
  waiting). Only WARNs: candidate 12 again from the US open (candles rate limits, live and demo at the
  same second every 5 min, retry 39–56 s, handled; 15 lines). App backup 14:00 fine. Nothing changed.
  Next 6-hour summary due after 15:45.

### 2026-12-10 15:47 UTC — hourly pass and 6-hour summary
- 0.31.0 healthy for 21 h, no ERROR lines, no orders. Trading check exit 3 (eToro Live Account, eToro
  Test demo and T212 Test agents running, LSE open until 16:30 UTC); no deploy needed (nothing
  waiting). Only WARNs: candidate 12 (candles rate limits, live and demo at the same second every 5
  min, retry 41–56 s, handled; about 40 lines). Scanner, history sync, learning hub and app backup
  15:00 fine. Nothing changed.
- Summary 09:45–15:47 (full text in `.watcher/summaries/20261210T154701Z.md`): agents ran in LSE, no
  orders or ERRORs, candidate 12 from the US open; nothing fixed or deployed. Waiting for the owner:
  candidates 6 and 11 and the watcher's two tokens.

### 2026-12-10 16:5x UTC — hourly pass
- Quiet: 0.31.0 healthy for 22 h, no ERROR lines, no orders. Trading check exit 3 (eToro Live Account,
  eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); no deploy needed (nothing
  waiting). Only WARNs: candidate 12 (candles rate limits every 5 min, retry 42–55 s, handled).
  Scanner, history sync and app backup 16:00 fine. Nothing changed. Next 6-hour summary due after 21:47.

### 2026-12-10 17:5x UTC — hourly pass
- Quiet: 0.31.0 still running (up 23 h, healthy), no ERROR lines, no orders. Trading check exit 3
  (eToro Live Account, eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC).
  The owner's commit 2ea9149 (R116, 0.32.0, 16:58) is not deployed yet; the watcher does not deploy
  while anything is trading, so it waits for a pass with exit 0 (or the owner's deploy). Only WARNs:
  candidate 12 (59 candles rate limits in 70 min, handled) and five TLS handshake lines (candidate
  2). Scanner, history sync, learning hub and app backup 17:00 fine. Nothing changed. Next 6-hour
  summary due after 21:47.

### 2026-12-10 18:5x UTC — hourly pass
- 0.31.0 still running (up 24 h, healthy), no ERROR lines. Trading check exit 3 (eToro Live Account
  with 6 open positions, eToro Test demo with 9, T212 Test agent running, NYSE open until 21:00 UTC);
  no deploy (0.32.0 / 2ea9149 still waits for an exit-0 pass or the owner's deploy). Seven real
  open orders 18:35–18:38 (REAL-MONEY audit warns), one real `order_lookup` 404 at 18:36 and one
  demo at 18:41 (candidate 7). Candidate 10 at 18:39 (live and demo) and 18:44 (demo): tick
  cancelled, treated as stopped, fails closed. Candidate 12 continues (candles every 5 min, retry
  23–55 s) plus `costs` limits (retry 1 s) at :01/:06/:16/:31 on both accounts, handled. Scanner and
  app backup 18:00 fine. Nothing changed (order flow). Next 6-hour summary due after 21:47.

### 2026-12-10 19:5x UTC — hourly pass
- 0.31.0 still running (up 25 h, healthy). Trading check exit 3 (eToro Live Account with 7 open
  positions, eToro Test demo with 8, T212 Test agent running, NYSE open until 21:00 UTC); no deploy
  (0.32.0 / 2ea9149 waits for an exit-0 pass or the owner's deploy). One real open order 18:38
  (filled in 1.2 s) and a few more audit warns. Candidate 10 at 18:39 (live and demo). Candidate 12
  continues (about 70 rate-limit lines, handled). New: one ERROR at 19:11 `request failed`
  `/api/v1/instruments/search` "context canceled" (the browser gave up; candidate 14), with
  "REST quote fallback failed ... context canceled" WARNs around it (19:10, 19:11, 19:25) and one
  "overview: reading an account failed". Nothing changed (order flow / request volume). Next
  6-hour summary due after 21:47.

### 2026-12-10 20:5x UTC — hourly pass
- 0.31.0 still running (up 26 h, healthy), no ERROR lines. Trading check exit 3 (eToro Live Account
  with 6 open positions, eToro Test demo with 11, T212 Test 2 orders in flight, NYSE open until 21:00
  UTC); no deploy (0.32.0 waits for an exit-0 pass or the owner's deploy). Five real open orders
  19:47–20:25 (REAL-MONEY audit warns). Candidate 12 continues (candles/rates limits, retry 1–44 s,
  handled). Candidate 10 on demo at 20:19 and 20:29 (a `costs` call timed out, tick cancelled, fails
  closed). Candidate 7: demo `order_lookup` 404 at 20:28 and 20:33. T212 order 404 at 20:00 and 20:05
  (candidate 8). App backup 20:00 fine. Nothing changed (order flow). Next 6-hour summary due after
  21:47.

### 2026-12-10 21:49 UTC — hourly pass and 6-hour summary
- 0.31.0 still running (healthy, up 27 h), no ERROR lines. Trading check exit 3 (eToro Test demo:
  the crypto agent is running and the crypto session is open until 22:00 UTC); no deploy (0.32.0
  waits for an exit-0 pass or the owner's deploy). Demo open orders 20:40 and 20:42 filled in
  1–2 s; four real closes at 20:50 (REAL-MONEY audit warns). Demo `close_order_info` 404 x3 at 20:55
  with two "supervisor pass had errors" (candidate 9); T212 order 404 x3 at 20:55–20:56 (candidate 8);
  candle rate limits (retry 33–42 s, candidate 12); one 1 s stream drop at 21:01. App backup 21:00
  fine. Nothing changed (order flow).
- Summary 15:47–21:49 (full text in `.watcher/summaries/20261210T214909Z.md`): NYSE session traded
  cleanly, recurring candidates unchanged, nothing fixed or deployed. Waiting for the owner:
  candidates 6 and 11 and the watcher's two tokens.

### 2026-12-10 22:49 UTC — hourly pass
- Quiet: the app is 0.32.0 (build 370), up since 21:50 (deployed after the 21:49 pass), healthy,
  trading check exit 0 (not trading, 3 accounts), 3 accounts reconciled, no ERROR lines, no orders.
  Only the start-up REAL_TRADING=on warning, one T212 rate-limit hit at start (candidate 1) and two
  1 s eToro stream drops (22:11, 22:48). App backup 22:00 fine. Nothing to fix or deploy. Next
  6-hour summary due after 03:49.

### 2026-12-10 23:5x UTC — hourly pass
- 0.32.0 (build 370) healthy for 2 h, no ERROR lines. Trading check exit 3 (eToro Live Account and
  eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. One real
  open order at 23:25 was accepted, then rejected by eToro: "Min pip validation failure ... Min pip
  0.001, StopRate 5.24906, ValidRate 5.251" (candidate 11 again; nothing opened, no money moved).
  Two 1 s stream drops (22:48, 23:25), reconnected. Scanner, history sync, learning hub and app
  backup 23:00 fine. Nothing changed (order flow). Next 6-hour summary due after 03:49.

### 2026-12-11 00:4x UTC — hourly pass
- 0.32.0 healthy (up 3 h), no ERROR lines. Trading check exit 3 (eToro Live Account and eToro Test
  demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. One demo open order at
  00:10 was accepted, and 2 s later the position was closed at once as "non-conforming fill: stop
  4.26 on the wrong side of the open rate 4.24" (the fill price moved past the planned stop; the
  guard worked, closed and filled, demo; candidate 15). `close_order_info` 404 after that close
  (candidate 9). One 1 s demo stream drop at 00:41. Scanner, history sync, learning hub, mail and app
  backup 00:00 fine. Nothing changed (order flow). Next 6-hour summary due after 03:49.

### 2026-12-11 01:4x UTC — hourly pass
- 0.32.0 healthy (up 4 h), no ERROR lines. Trading check exit 3 (eToro Live Account running with 2
  open positions, eToro Test demo with 1; ASX open until 05:00 UTC); nothing waiting to deploy. One
  demo open at 01:25 and two real opens (01:25, 01:45), all accepted and filled in 1–2 s (expected
  REAL-MONEY audit warns). One demo `order_lookup` 404 at 01:25 (candidate 7), one 1 s demo stream
  drop at 00:41. Scanner, history sync, learning hub and app backup 01:00 fine. Nothing changed.
  Next 6-hour summary due after 03:49.

### 2026-12-11 02:5x UTC — hourly pass
- 0.32.0 healthy (up 5 h), no ERROR lines. Trading check exit 3 (eToro Live Account running with 1
  open position, eToro Test demo running; ASX open until 05:00 UTC); nothing waiting to deploy. Real
  opens 01:45, 01:55 (x2), 02:45 and demo open 01:55 all filled in 1–2 s (expected REAL-MONEY audit
  warns). **Candidate 6 again: two demo crypto opens (02:10, 02:50) accepted, then rejected by eToro
  "manual Trading is disallowed for this instrument type(10:CRYPTO)"** (nothing opened, no money
  moved; waiting for the owner). Demo `order_lookup` 404 at 01:55 (candidate 7); one 1 s demo stream
  drop at 02:02 with two portfolio reads "unexpected EOF" in the same second. Scanner, history sync,
  learning hub and app backup 02:00 fine. Nothing changed (order flow). Next 6-hour summary due
  after 03:49.

### 2026-12-11 03:51 UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (up 6 h), no ERROR lines. Trading check exit 3 (eToro Live Account running with 2
  open positions, eToro Test demo running; ASX open until 05:00 UTC); nothing waiting to deploy.
  Real opens 02:45 and 03:45 filled in 1–2 s (REAL-MONEY audit warns, the only WARNs besides the
  one below). **Candidate 6 is frequent now: about 15 demo crypto opens from 02:50 to 03:15 (every
  5 min, often two or three per cycle) accepted then rejected by eToro "manual Trading is disallowed
  for this instrument type(10:CRYPTO)"**; each also sends a mail (about 15 mails). Nothing opened, no
  money moved. Demo `order_lookup` 404 at 03:00, real at 03:45 (candidate 7). Scanner, history
  sync, learning hub and app backup 03:00 fine. Nothing changed (order flow).
- Summary 21:49–03:51 (full text in `.watcher/summaries/20261211T035119Z.md`): ASX session traded,
  recurring candidates unchanged, nothing fixed or deployed. Waiting for the owner: candidates 6, 11
  and 15 and the watcher's two tokens.

### 2026-12-11 04:5x UTC — hourly pass
- Quiet: 0.32.0 healthy, no ERROR lines, no new orders since the real open at 03:45 (filled in 2 s,
  with the `order_lookup` 404 of candidate 7). Trading check exit 3 (eToro Live Account and eToro
  Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Scanner, history
  sync, learning hub and app backup 04:00 fine. Nothing changed. Next 6-hour summary due after 09:51.

### 2026-12-11 05:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 8 h), no ERROR lines, no orders, no crypto rejections this window. Trading
  check exit 3 (eToro Test demo crypto agent running, crypto session open until 22:00 UTC); nothing
  waiting to deploy. One 1 s demo stream drop at 05:05 (reconnected). Scanner, history sync, learning
  hub, after-close learning and app backup 05:00 fine. Nothing changed. Next 6-hour summary due after 09:51.

### 2026-12-11 06:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 9 h), no WARN or ERROR lines, no real-account orders. Trading check exit 3
  (eToro Test demo crypto agent running, crypto session open until 22:00 UTC); nothing waiting to
  deploy. One demo crypto open at 06:20 accepted then rejected by eToro in 1.4 s, "disallowed for this
  instrument type(10:CRYPTO)" (candidate 6, waiting for the owner). History sync, learning hub and app
  backup 06:00 fine. Nothing changed. Next 6-hour summary due after 09:51.

### 2026-12-11 07:5x UTC — hourly pass
- 0.32.0 healthy (up 10 h), no ERROR lines. Trading check exit 3 (eToro Test demo crypto agent
  running, crypto session open until 22:00 UTC); nothing waiting to deploy. **Candidate 6 again: 9
  demo crypto opens 07:20–07:50 (every 5 min, up to two per cycle), each accepted then rejected by
  eToro in 1.4 s "disallowed for this instrument type(10:CRYPTO)", one mail per rejection**; nothing
  opened, no money moved (waiting for the owner). Demo `order_lookup` 404 at 07:45 and 07:50
  (candidate 7). No real-account orders. History sync, learning hub and app backup 07:00 fine.
  Nothing changed (order flow). Next 6-hour summary due after 09:51.

### 2026-12-11 08:5x UTC — hourly pass
- 0.32.0 healthy (up 11 h), no ERROR lines. Trading check exit 3 (eToro Live Account, eToro Test demo
  and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. **Candidate 6
  again: 9 demo crypto opens 07:45–08:05 (two or three per 5-min cycle), each accepted then rejected
  by eToro in about 1.5 s "disallowed for this instrument type(10:CRYPTO)", one mail per rejection**;
  none after 08:05, nothing opened, no money moved (waiting for the owner). Demo `order_lookup` 404 at
  07:45, 07:50 and 08:00 (candidate 7). No real-account orders. Scanner, history sync, learning hub
  and app backup 08:00 fine. Nothing changed (order flow). Next 6-hour summary due after 09:51.

### 2026-12-11 09:54 UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (up 12 h), no WARN or ERROR lines in the last 70 min. Trading check exit 3 (eToro
  Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing
  waiting to deploy. **Candidate 6 again: two demo crypto opens (09:45, 09:50), each accepted then
  rejected by eToro in about 1.5 s "disallowed for this instrument type(10:CRYPTO)", one mail each**;
  nothing opened, no money moved (waiting for the owner). Scanner, history sync, learning hub, T212
  list refresh and app backup 09:00 fine. Nothing changed (order flow).
- Summary 03:51–09:54 (full text in `.watcher/summaries/20261211T095400Z.md`): agents ran through
  ASX and LSE, no ERRORs, candidate 6 recurring on demo; nothing fixed or deployed. Waiting for the
  owner: candidates 6, 11, 15 and the watcher's two tokens.

### 2026-12-11 10:5x UTC — hourly pass
- 0.32.0 healthy (up 13 h), no ERRORs; only the two real-order audit warns (09:55, 10:15). Trading
  check exit 3 (live, demo with 1 position, T212 agents running, LSE open until 16:30 UTC); nothing
  waiting to deploy. Demo crypto open at 09:45 rejected again by eToro (candidate 6, in the window's
  start); app backup 10:00 fine. Nothing changed. Next 6-hour summary due after 15:54.

### 2026-12-11 11:5x UTC — hourly pass
- 0.32.0 healthy (up 14 h), no ERRORs. Trading check exit 3 (live, demo, T212 agents running, LSE
  open until 16:30 UTC); nothing waiting to deploy. Demo crypto opens rejected by eToro five more
  times (10:45, 10:50, 10:55, 11:00; candidate 6, nothing opened). One 1 s demo stream drop 11:36.
  Only WARN in the window; no real orders. App backup 11:00 fine. Nothing changed. Next 6-hour
  summary due after 15:54.

### 2026-12-11 12:5x UTC — hourly pass
- 0.32.0 healthy (up 15 h), no ERRORs. Trading check exit 3 (live, demo, T212 agents running, LSE
  open until 16:30 UTC); nothing waiting to deploy. Demo crypto opens rejected by eToro again, 8
  times (12:10, 12:25, 12:30 x2, 12:35, 12:45 x2, 12:50; candidate 6, nothing opened, one mail
  each), one demo `order_lookup` 404 at 12:25 (candidate 7), the only WARN. No real orders. App
  backup 12:00 fine. Nothing changed. Next 6-hour summary due after 15:54.

### 2026-12-11 13:5x UTC — hourly pass
- 0.32.0 healthy (up 16 h), no ERRORs. Trading check exit 3 (live, demo with 1 position, T212 agents
  running, LSE open until 16:30 UTC); nothing waiting to deploy. Demo crypto opens rejected by eToro
  again, 7 times (12:45 x2, 12:50, 13:35, 13:50 x4; candidate 6, nothing opened, one mail each); one
  demo open at 13:10 filled in 1.6 s; demo `order_lookup` 404 at 13:35 and 13:50 x2 (candidate 7);
  one 1 s demo stream drop 13:00. No real orders. App backup 13:00 fine. Nothing changed (order
  flow). Next 6-hour summary due after 15:54.

### 2026-12-11 14:5x UTC — hourly pass
- 0.32.0 healthy (up 17 h), no ERRORs. Trading check exit 3 (live and demo agents with 7 open
  positions each, T212 1 order in flight; NYSE opens 14:30); nothing waiting to deploy. About 12
  real opens 14:25–14:52 (audit warns, none rejected in this window). Candidate 12 is heavy from
  the US open: about 35 candle/rates rate limits (retry 6–54 s, live and demo at the same second),
  handled. Candidate 10 recurred (live 14:34, 14:39, 14:44, 14:49, 14:54; demo 14:39, 14:44,
  14:49): tick cancelled, treated as stopped, fails closed. Demo crypto opens rejected again
  (13:50 x4, candidate 6, nothing opened), demo `order_lookup` 404s x7 (candidate 7), one T212
  order 404 at 14:45 (candidate 8). Nothing changed (order flow / request volume). Next 6-hour
  summary due after 15:54.

## Waiting for the owner

- **Crypto orders rejected by eToro** (2026-12-06 16:25–16:35): "manual Trading is disallowed for
  this instrument type(10:CRYPTO)", on the demo and the real account. The account or API key may
  not be enabled for crypto through the Public API, or eToro does not allow API crypto orders.
  This touches the crypto order shape (guardrail 3), so the watcher has not changed anything.
  Suggest checking `docs/etoro-api.md` / eToro for crypto API access before the agent is left
  running; the repeated real-account attempts cost nothing but are noise.
- The watcher's two tokens (earlier note).

## Improvement candidates

| # | Seen | Idea | Status |
|---|---|---|---|
| 1 | 2026-12-05 | T212 account summary hits its 1-per-5 s limit: check whether two callers (supervisor and live view) read it in the same window and share one read | to look at |
| 3 | 2026-12-05 | Disk space: warn early when the host or Docker disk is nearly full (deploy.sh --status and the app's system page), before a build or the database fails | to look at |
| 4 | 2026-12-05 | Tests that depend on the machine's locale or time zone: run the web tests under a second locale in `make check` | to look at |
| 5 | 2026-12-05 (again 12-06) | A web tab with an expired session keeps polling status and events with 401 every minute: stop polling (go to the login page) after a 401 | done 2026-12-06: a 401 on any call but sign-in shows the sign-in page with "Your session ended" (web/src/lib/session.tsx, api.ts; session.test.tsx); the owner saw it as "Status unknown" in the header |
| 6 | 2026-12-06 | After eToro rejects an order with "manual Trading is disallowed for this instrument type", stop retrying that instrument type on that account (back off or pause the crypto agent with a visible reason) instead of sending a new order every cycle. Touches order flow: needs the owner | waiting for the owner |
| 7 | 2026-12-06 | `order_lookup` 404 (warn) right after an accepted open: check whether the lookup uses the wrong id or runs too early, and log it as expected while the order is still being registered | to look at |
| 8 | 2026-12-07 | T212 buy 371b3399… returns 404 on every poll and on cancel (probably already filled, cancelled or expired at T212); the supervisor retries each pass for 10+ min. After a 404 on cancel, check order history and close the local record instead of repeating | to look at (touches order flow; owner's view wanted) |
| 9 | 2026-12-07 | eToro `close_order_info` 404 shortly after a close_position: treat as "still registering" and retry later at debug level, as for candidate 7 | to look at |
| 10 | 2026-12-07 | `readAgentState` hit "context deadline exceeded" twice (14:34, 14:39) while MariaDB or the tick was busy: check the timeout and what held the database (again 12-07 19:39–20:04, every ~5–10 min on demo; 12-08 14:34–15:29 every ~5 min on live and demo, so now frequent) | to look at |
| 11 | 2026-12-08 | eToro rejected a real open (14:30) with "Min pip validation failure": the stop was 0.43 (about 0.14 %) from the valid rate (stop 316.2279 vs valid 315.7999). Check that the stop is checked against a fresh price (the quote moved between sizing and send) and re-validate the distance just before sending. Touches stop/order flow: owner's view wanted (again 12-10 23:25: stop 5.24906 vs valid 5.251, min pip 0.001) | to look at (owner) |
| 12 | 2026-12-08 | eToro `market_data` quota (candles, rates, search) is hit every few minutes on live and demo with 7 and 6 open positions (~45 warns/hour, retry 6–56 s, handled). Check whether live and demo scans share one quota, cache candles per instrument across accounts, and log handled limits at info/debug | to look at |
| 13 | 2026-12-08 | New in 0.29.0: the research run is refused with a WARN ("ran less than 10 minutes ago: conflict") every 5 min on the live account; a rate-guard refusal is expected, so log it at info/debug or align the caller's interval with the 10 min guard | to look at |
| 14 | 2026-12-10 | A search the browser abandons (context canceled) is logged at ERROR (`request failed`, /api/v1/instruments/search, 19:11) and its REST quote fallback at WARN: a client cancel is not a server fault, log it at info/debug | to look at |
| 15 | 2026-12-11 | A demo open (00:10) filled at 4.24 with the stop at 4.26 on the wrong side, so it was closed at once ("non-conforming fill"). The guard is right; check whether the stop is placed from the quote at sizing time and re-validate it against the latest price just before sending, so fewer entries are opened and closed within seconds (same family as candidate 11). Touches stop/order flow: owner's view wanted | to look at (owner) |
| 16 | 2026-12-14 | A real open (14:30) was stored as partially_filled, then the supervisor's pass failed with "orders.Update: order is no longer partially_filled after 1 sends: conflict" (14:31, one WARN). Two writers updated the same order (executor poll and supervisor?); check that the conflict is re-read and applied rather than leaving the order to the next pass. Touches order state: owner's view wanted | to look at (owner) |
| 2 | 2026-12-05 | TLS handshake warnings from untrusted-certificate browsers flood the warn level: log them at debug, or count them | to look at |

### 2026-12-11 15:55 UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (up 18 h), no ERRORs. Trading check exit 3 (live 7 open positions, demo 10, T212 1
  order in flight; NYSE open until 21:00 UTC); nothing waiting to deploy. One real open 14:47 (audit
  warn, filled). Candidate 10 steady, every 5 min (live 14:49–15:44, demo 14:49, 15:04, 15:29–15:54):
  tick cancelled, treated as stopped, fails closed. Candidate 12 rate limits continue, handled. Demo
  `order_lookup` 404s 15:00–15:08 (candidate 7). App backup 15:00 fine. Nothing changed (order flow).
- Summary 09:54–15:55 (full text in `.watcher/summaries/20261211T155550Z.md`): no ERRORs, agents
  traded LSE and the US open; nothing fixed or deployed. Waiting for the owner: candidates 6, 11, 15
  and the watcher's two tokens.

### 2026-12-11 16:56 UTC — hourly pass
- 0.32.0 healthy (up 19 h), no ERRORs, 127 WARNs in 70 min. Trading check exit 3 (live 7 open
  positions, demo 10, T212 1 order in flight; NYSE open until 21:00 UTC); nothing waiting to deploy.
  Real opens around 15:51 (audit warn, filled). Candidate 10 recurring (15:49, 15:54 …), candidate
  12 rate limits steady and handled, `close_order_info` 404 x2 at 16:25 (candidate 9). App backup
  16:00 fine. Nothing changed (order flow). Next 6-hour summary due after 21:55.

### 2026-12-11 17:5x UTC — hourly pass
- 0.32.0 healthy (up 20 h), no ERRORs. Trading check exit 3 (live 6 open positions, demo 12, T212 1
  order in flight; NYSE open until 21:00 UTC); nothing waiting to deploy. Two real-account audit
  warns (orders), one "eToro refused a request", two REST quote fallback failures. Candidate 12
  rate limits steady and handled; candidate 10 four times (tick errors twice); TLS noise (candidate
  2). App backup 17:00 fine. Nothing changed (order flow). Next 6-hour summary due after 21:55.

### 2026-12-11 18:5x UTC — hourly pass
- 0.32.0 healthy (up 21 h), no ERRORs. Trading check exit 3 (live 5 open positions, demo 11, T212 1
  order in flight; NYSE open until 21:00 UTC); nothing waiting to deploy. One real open 18:03 (audit
  warn) with an `order_lookup` 404 a second later (candidate 7). Candidate 10 every 5 min on live
  (18:24–18:54, two with a candle request timeout); candidate 12 rate limits steady and handled;
  TLS noise (candidate 2). App backup 18:00 fine. Nothing changed (order flow). Next 6-hour
  summary due after 21:55.

### 2026-12-11 19:5x UTC — hourly pass
- 0.32.0 healthy (up 22 h), no ERRORs. Trading check exit 3 (live 5 open positions, demo 12, T212 1
  order in flight; NYSE open until 21:00 UTC); nothing waiting to deploy. One real-account audit warn
  at 19:08 with two "eToro refused a request" (19:08, 19:21). Candidate 10 every 5 min (18:54–19:24+),
  candidate 12 rate limits steady and handled, TLS noise at 19:05 (candidate 2). App backup 19:00
  fine. Nothing changed (order flow). Next 6-hour summary due after 21:55.

### 2026-12-11 20:5x UTC — hourly pass
- 0.32.0 healthy (up 23 h), no ERRORs, 99 WARNs in 70 min. Trading check exit 3 (live 1 open
  position, demo 5, T212 agent running; NYSE open until 21:00 UTC); nothing waiting to deploy. Real
  and demo orders in the window with a few "eToro refused a request" and "supervisor pass had errors"
  (candidates 7, 9, 11 family), two "Trading 212 refused a request" (candidate 8), one mail sent.
  Candidate 10 three times, candidate 12 rate limits steady and handled. App backup 20:00 fine.
  Nothing changed (order flow). Next 6-hour summary due after 21:55.

### 2026-12-11 22:15 UTC — hourly pass and 6-hour summary
- 0.32.0 (build 370) restarted cleanly at 22:15:30 (exit 0, not OOM, restart count 0; cause not
  seen, no logs from 21:06 to 22:15). All 3 accounts reconciled; the live agent is paused (real-money
  agents never resume after a restart, OD26), demo and T212 agents resumed. Trading check exit 3
  (eToro Test demo agent running with 4 open positions); nothing waiting to deploy. Only the
  start-up REAL_TRADING=on warning in the window. App backup 21:00 fine. Nothing changed.
- Summary 15:55–22:15 (full text in `.watcher/summaries/20261211T221547Z.md`): no ERRORs, NYSE
  traded, candidates 7–10 and 12 recurring (order flow, left alone); nothing fixed or deployed.
  Waiting for the owner: candidates 6, 11, 15, the watcher's two tokens, and a manual start of the
  live agent if wanted.

### 2026-12-11 23:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up ~1 h since the 22:15 restart), no ERRORs, no orders. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. Only the start-up REAL_TRADING=on warning and TLS handshake noise at 22:16 (candidate 2). App backup 23:00 fine. Nothing changed. Next 6-hour summary due after 04:15.

### 2026-12-12 00:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 2 h), no WARN or ERROR lines in 70 min, no orders. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. App backup 00:00 fine. Nothing changed. Next 6-hour summary due after 04:15.

### 2026-12-12 01:16 UTC — hourly pass
- Quiet: 0.32.0 healthy (up 3 h), no WARN or ERROR lines in 70 min, no orders. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. App backup 01:00 fine. Nothing changed. Next 6-hour summary due after 04:15.

### 2026-12-12 02:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 4 h), no WARN or ERROR lines in 70 min, no orders. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. App backup 02:00 fine. Nothing changed. Next 6-hour summary due after 04:15.

### 2026-12-12 03:17 UTC — hourly pass
- Quiet: 0.32.0 healthy (up 5 h), no WARN or ERROR lines in 70 min, no orders. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. App backup 03:00 fine. Nothing changed. Next 6-hour summary due after 04:15.

### 2026-12-12 04:18 UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (up 6 h), no ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. One WARN: demo `order_lookup` 404 at 04:05 (candidate 7, order flow, left alone). App backup 04:00 fine. Nothing changed.
- Summary 22:15–04:18 (full text in `.watcher/summaries/20261212T041800Z.md`): 0.32.0 healthy after the 22:15 restart, demo agent running, no orders or ERRORs; nothing fixed or deployed. Waiting for the owner: candidate 6 and the watcher's two tokens.

### 2026-12-12 05:18 UTC — hourly pass
- 0.32.0 healthy (up 7 h), no ERROR lines. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. Demo agent sent orders from 04:10 (about 48 order-state lines, no rejections); 11 demo `order_lookup` 404s 04:45–05:15 (candidate 7, order flow, left alone); four TLS handshake warnings at 05:06–05:07 (candidate 2). App backup 05:00 fine. Nothing changed. Next 6-hour summary due after 10:18.

### 2026-12-12 06:1x UTC — hourly pass
- 0.32.0 healthy (up 8 h), no ERROR lines. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. 10 WARNs in 70 min: demo `order_lookup` 404s at 05:15 (x3) and 05:50–05:55 (x5) (candidate 7); one 1 s eToro stream drop at 05:18 (reconnected); one "supervisor pass had errors" at 06:07 from a single Trading 212 `account_summary` HTTP 500 (broker-side, one-off, next pass will show if it recurs). 20 order-state lines, no rejections. App backup 06:00 fine. Nothing changed. Next 6-hour summary due after 10:18.

### 2026-12-12 07:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 9 h), no WARN or ERROR lines in 70 min, no orders (only UI polling, 200). Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. The Trading 212 HTTP 500 from 06:07 did not recur. App backup 07:00 fine. Nothing changed. Next 6-hour summary due after 10:18.

### 2026-12-12 08:19 UTC — hourly pass
- 0.32.0 healthy (up 10 h), no ERROR lines. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. 4 WARNs in 70 min, all demo `order_lookup` 404s (07:20, 07:55 x2, 08:05; candidate 7, order flow, left alone). No rejections, no stream drops. App backup 08:00 fine. Nothing changed. Next 6-hour summary due after 10:18.
### 2026-12-12 09:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 11 h), no ERROR lines. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. One WARN in 70 min: a 1 s eToro stream drop at 09:08 (reconnected). No orders, only UI polling (200). App backup 09:00 fine. Nothing changed. Next 6-hour summary due after 10:18.

### 2026-12-12 10:20 UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (up 12 h), no ERROR lines. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. One WARN in 70 min: demo `order_lookup` 404 at 10:15 (candidate 7, order flow, left alone). App backup 10:00 fine. Nothing changed.
- **New: the watcher container's root filesystem shows 0 bytes free (overlay, 99 GB, 100 %) and Claude Code's temp directory reported "disk full"**; the Mac volume with the repo has 18 GB free. Commands still ran, but long outputs may be cut. Waiting for the owner: free space in the watcher container / Docker storage.
- Summary 04:18–10:20 (full text in `.watcher/summaries/20261212T102003Z.md`): 0.32.0 healthy, demo agent running, no ERRORs, candidate 7 recurring, one T212 HTTP 500 that did not recur; nothing fixed or deployed. Waiting for the owner: candidate 6, the watcher's two tokens, free disk space.

### 2026-12-12 18:20 UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (up 20 h), no ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. Only five TLS handshake warnings at 17:12 (candidate 2); UI polling 200. App backup 18:00 fine. No notes exist for 10:20–17:10 (the watcher container's disk was full), so that stretch was not watched. Nothing changed.
- Summary 10:20–18:20 (full text in `.watcher/summaries/20261212T182039Z.md`): 0.32.0 healthy, demo agent running, no ERRORs in the last 70 min; nothing fixed or deployed. Waiting for the owner: candidate 6, the watcher's two tokens, free disk space in the watcher container.

### 2026-12-12 19:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 21 h), no WARN or ERROR lines in 70 min, no orders (UI polling 200). Trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. App backup 19:00 fine. Nothing changed. Next 6-hour summary due after 00:20.

### 2026-12-12 20:2x UTC — hourly pass (partly blind)
- 0.32.0 healthy (up 22 h); trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. App backup 20:00 fine. **The log scan could not be read: the watcher container's root filesystem is 100 % full (0 bytes free), so Claude Code reported "disk full" and dropped the output of the WARN/ERROR grep.** The 19:2x pass was quiet; this hour is unverified for WARN/ERROR lines. Nothing changed. Still waiting for the owner: free space in the watcher container / Docker storage. Next 6-hour summary due after 00:20.

### 2026-12-12 21:2x UTC — hourly pass (partly blind)
- 0.32.0 healthy (up 23 h); trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. App backup 21:00 fine. Claude Code again reported "disk full" (0 MB free in the watcher container); the WARN/ERROR scans printed nothing or a count of 0 next to that message, so this hour is unverified, not confirmed quiet. Nothing changed. Still waiting for the owner: free space in the watcher container / Docker storage. Next 6-hour summary due after 00:20.

### 2026-12-12 22:2x UTC — hourly pass (partly blind)
- 0.32.0 healthy (up 24 h); trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. App backup 22:00 fine. The watcher container's root filesystem is still 100 % full (`df`: 99 G, 0 free), Claude Code again reported "disk full", the saved log output was too large to re-read, and the WARN/ERROR count printed 0 next to that message, so this hour is unverified, not confirmed quiet. Nothing changed. Still waiting for the owner: free space in the watcher container / Docker storage. Next 6-hour summary due after 00:20.

### 2026-12-12 23:2x UTC — hourly pass (log scan read this time)
- 0.32.0 healthy (up 25 h); trading check exit 3 (eToro Test demo agent running, 4 open positions); nothing waiting to deploy. App backup 23:00 fine. The saved log (22:12–23:2x) was grepped for WARN/ERROR directly: one WARN, a 1 s eToro stream drop at 22:43 (reconnected); no ERRORs, no orders, UI polling 200. The watcher container's root filesystem is still 100 % full (`df`: 0 free) and Claude Code again said "disk full" on the trading check, but this hour's scan is verified. Nothing changed. Still waiting for the owner: free space in the watcher container / Docker storage. Next 6-hour summary due after 00:20.

### 2026-12-13 00:2x UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (up 26 h), no ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. WARNs in 70 min: only TLS handshake noise (candidate 2; 3 at 23:45, 7 at 00:16 when a tab loaded). App backup 00:00 fine. Nothing changed.
- Summary 18:20–00:23 (full text in `.watcher/summaries/20261213T002303Z.md`): 0.32.0 healthy, demo agent running, no ERRORs, one 1 s stream drop at 22:43; nothing fixed or deployed. Waiting for the owner: candidate 6, the watcher's two tokens, free disk space in the watcher container.

### 2026-12-13 01:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 27 h), no ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. The only WARNs were TLS handshake noise at 00:16 (candidate 2) when a tab loaded; UI polling 200. History sync, learning hub and app backup 01:00 fine. Nothing changed. Next 6-hour summary due after 06:23.

### 2026-12-13 02:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 28 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync, learning hub, mail and app backup 02:00 fine. Nothing changed. Next 6-hour summary due after 06:23.

### 2026-12-13 03:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 29 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync, learning hub and app backup 03:00 fine. Nothing changed. Next 6-hour summary due after 06:23.

### 2026-12-13 04:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 30 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync, learning hub and app backup 04:00 fine. Nothing changed. Next 6-hour summary due after 06:23.

### 2026-12-13 05:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 31 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync, learning hub and app backup 05:00 fine. Nothing changed. Next 6-hour summary due after 06:23.

### 2026-12-13 06:2x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (up 32 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. App backup 06:00 fine. Nothing changed.
- Summary 00:23–06:25 (full text in `.watcher/summaries/20261213T062500Z.md`): 0.32.0 healthy, live and demo agents running, no WARN or ERROR lines after 01:00, nothing fixed or deployed. Waiting for the owner: candidate 6, the watcher's two tokens, free disk space in the watcher container.

### 2026-12-13 07:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 33 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync, learning hub and app backup 07:00 fine. Nothing changed. Next 6-hour summary due after 12:25.

### 2026-12-13 08:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 34 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync, learning hub and app backup 08:00 fine. Nothing changed. Next 6-hour summary due after 12:25.

### 2026-12-13 09:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 35 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync, learning hub and app backup 09:00 fine. Nothing changed. Next 6-hour summary due after 12:25.

### 2026-12-13 10:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 36 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync, learning hub, mail and app backup 10:00 fine. Nothing changed. Next 6-hour summary due after 12:25.

### 2026-12-13 11:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 37 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync, learning hub and app backup 11:00 fine. Nothing changed. Next 6-hour summary due after 12:25.

### 2026-12-13 12:2x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (up 38 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync, learning hub and app backup 12:00 fine. Nothing changed.
- Summary 06:25–12:27 (full text in `.watcher/summaries/20261213T122700Z.md`): 0.32.0 healthy, live and demo agents running, no WARN or ERROR lines, nothing fixed or deployed. Waiting for the owner: candidate 6, the watcher's two tokens, free disk space in the watcher container.

### 2026-12-13 13:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 39 h), no orders, no ERRORs. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. One 1 s eToro stream drop at 13:19 (reconnected). App backup 13:00 fine. Nothing changed. Next 6-hour summary due after 18:27.

### 2026-12-13 14:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 40 h), no orders, no ERRORs; the only WARN is one 1 s eToro stream drop at 13:19 (reconnected). Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync and app backup 14:00 fine. Nothing changed. Next 6-hour summary due after 18:27.

### 2026-12-13 15:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 41 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync and app backup 15:00 fine. Nothing changed. Next 6-hour summary due after 18:27.


### 2026-12-13 16:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 42 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync and app backup 16:00 fine. Nothing changed. Next 6-hour summary due after 18:27.

### 2026-12-13 17:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 43 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync and app backup 17:00 fine. Nothing changed. Next 6-hour summary due after 18:27.

### 2026-12-13 18:28 UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (up 44 h), no orders, no ERRORs. Two WARN lines at 18:25: demo and real portfolio reads "unexpected EOF" at the same instant (one dropped connection, as on 12-07 and 12-08). Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. App backup 18:00 fine. Nothing changed.
- Summary 12:27–18:28 (full text in `.watcher/summaries/20261213T182831Z.md`): quiet Sunday, 0.32.0 healthy, one 1 s stream drop (13:19) and one paired portfolio EOF (18:25); nothing fixed or deployed. Waiting for the owner: candidate 6 and the watcher's tokens.

### 2026-12-13 19:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 45 h), no orders, no ERRORs; the only WARNs in the window are the paired portfolio "unexpected EOF" at 18:25 already noted. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync and app backup 19:00 fine. Nothing changed. Next 6-hour summary due after 00:28.

### 2026-12-13 20:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 46 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account agent running with 1 open position, eToro Test demo with 4); nothing waiting to deploy. History sync and app backup 20:00 fine. Nothing changed. Next 6-hour summary due after 00:28.

### 2026-12-13 21:1x UTC — hourly pass
- The whole stack (app, MariaDB, Mailpit) restarted at about 21:05–21:09: the app logged a clean "shutting down" at 21:05:09 and started twice (21:07:53 and 21:09:10, 0.32.0 build 370); all three containers were "up 9 s" at the check, so most likely a Docker Desktop or machine restart (cause not visible from the logs). Reconciliation of all 3 accounts passed; demo and T212 agents resumed; **the eToro Live Account agent stayed paused by design (OD26) and needs a person to start it again if wanted**. Only the expected REAL_TRADING=on warnings; no ERRORs, no orders. Trading check exit 3 (eToro Test demo agent running with 4 open positions); nothing waiting to deploy. Nothing changed. Next 6-hour summary due after 00:28.

### 2026-12-13 22:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (stack up about an hour since the 21:0x restart), no ERRORs, no orders; the only WARNs in the window are the two expected REAL_TRADING=on start-up warnings (21:07, 21:09). Trading check exit 3 (eToro Test demo agent running with 4 open positions); nothing waiting to deploy. App backup 22:00 fine. The eToro Live Account agent is still paused (needs a person to start it, OD26). Nothing changed. Next 6-hour summary due after 00:28.

### 2026-12-13 23:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up about 2 h since the 21:0x restart), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running with 4 open positions); nothing waiting to deploy. App backup 23:00 fine. The eToro Live Account agent is still paused (needs a person, OD26). Nothing changed. Next 6-hour summary due after 00:28.

### 2026-12-14 00:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (stack up about 3 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running with 5 open positions, was 4); nothing waiting to deploy. App backup 00:00 fine. The eToro Live Account agent is still paused (needs a person, OD26). Nothing changed. Next 6-hour summary due after 00:28.

### 2026-12-14 01:1x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (stack up about 4 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running with 4 open positions); nothing waiting to deploy. App backup 01:00 fine. The eToro Live Account agent is still paused (needs a person, OD26). Nothing changed.
- Summary 18:28–01:10 (full text in `.watcher/summaries/20261214T011044Z.md`): 0.32.0 healthy; stack restarted about 21:07 (cause unknown), live agent paused by design, demo agent 4–5 positions; no ERRORs, no orders; nothing fixed or deployed. Waiting for the owner: candidate 6 and the watcher's tokens.

### 2026-12-14 02:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (stack up about 5 h), no ERRORs, no orders; one 1 s eToro stream drop at 02:01 (reconnected). Trading check exit 3 (eToro Test demo agent running with 2 open positions, was 4); nothing waiting to deploy. App backup 02:00 fine. The eToro Live Account agent is still paused (needs a person, OD26). Nothing changed. Next 6-hour summary due after 07:10.

### 2026-12-14 05:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 8 h), no WARN or ERROR lines, no orders; only scanner runs, history sync (54 real / 6 demo, matching ours) and a learning-hub run. Trading check exit 3 (eToro Test demo agent running with 2 open positions); nothing waiting to deploy. App backup 05:00 fine. The eToro Live Account agent is still paused (OD26). Nothing changed. Next 6-hour summary due after 07:10.

### 2026-12-14 03:1x UTC — hourly pass
- 0.32.0 healthy (app up 6 h), no WARN or ERROR lines. One demo open at 02:45 (accepted, filled in 4 s) and closed at once as a non-conforming fill (stop 12.52 on the wrong side of the open rate 12.2; candidate 15, the guard worked, order flow left alone). Trading check exit 3 (eToro Test demo agent running with 2 open positions); nothing waiting to deploy. App backup 03:00 fine. The eToro Live Account agent is still paused (OD26). Nothing changed. Next 6-hour summary due after 07:10.

### 2026-12-14 04:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 7 h), no WARN or ERROR lines, no orders; only scanner runs, history sync (54 real / 6 demo stored, matching ours). Trading check exit 3 (eToro Test demo agent running with 2 open positions); nothing waiting to deploy. App backup 04:00 fine. The eToro Live Account agent is still paused (OD26). Nothing changed. Next 6-hour summary due after 07:10.

### 2026-12-14 06:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 9 h), no ERRORs, no orders; one 1 s eToro demo stream drop at 05:59 (reconnected). Trading check exit 3 (eToro Test demo agent running with 2 open positions); nothing waiting to deploy. App backup 06:00 fine. The eToro Live Account agent is still paused (OD26). Nothing changed. Next 6-hour summary due after 07:10.

### 2026-12-14 07:1x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up 10 h), no ERRORs, no orders; one 1 s eToro demo stream drop at 06:36 (reconnected). Trading check exit 3 (eToro Test demo agent running with 2 open positions); nothing waiting to deploy. History sync, mail and app backup 07:00 fine. The eToro Live Account agent is still paused (OD26). Nothing changed.
- Summary 01:10–07:12 (full text in `.watcher/summaries/20261214T071244Z.md`): 0.32.0 healthy, demo agent 2 positions, no ERRORs, short stream drops only, one non-conforming-fill close at 02:45 (candidate 15); nothing fixed or deployed. Waiting for the owner: candidate 6 and the watcher's tokens.

### 2026-12-14 08:1x UTC — hourly pass
- 0.32.0 healthy (app up 11 h), no ERRORs; one 1 s eToro demo stream drop at 07:51 (reconnected). At 08:03 the LSE open recovered two held longs (D84, now at no loss as read): one demo close (P&L $11.66) and one real close (P&L $0.04); both sent, accepted and filled in 1–10 s; the real close wrote the expected REAL-MONEY audit warn. The demo close was followed by a `close_order_info` 404 and one "supervisor pass had errors" (candidate 9, order flow, left alone). Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner, history sync (55 real / 8 demo, matching ours) and app backup 08:00 fine. Nothing changed. Next 6-hour summary due after 13:12.

### 2026-12-14 09:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 12 h), no ERRORs, no orders; the only WARN lines in the 70 min are the 08:03 recovered closes already noted above (real close audit warn, demo `close_order_info` 404, candidate 9). Trading check exit 3 (eToro Test demo with 2 open positions, T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. App backup 09:00 fine. Nothing changed. Next 6-hour summary due after 13:12.

### 2026-12-14 10:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 13 h), no WARN or ERROR lines, no orders, fills, closes or stream drops in the 70 min; only UI traffic (a login at 09:04, 200s). Trading check exit 3 (eToro Test demo with 2 open positions, T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. App backup 10:00 fine. Nothing changed. Next 6-hour summary due after 13:12.

### 2026-12-14 11:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 14 h), no ERRORs, no orders; one 1 s eToro demo stream drop at 10:22 (reconnected). Trading check exit 3 (eToro Test demo with 2 open positions, T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. App backup 11:00 fine. Nothing changed. Next 6-hour summary due after 13:12.

### 2026-12-14 12:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 15 h), no WARN or ERROR lines, no orders, fills, closes or stream drops in the 70 min; only UI traffic (200s). Trading check exit 3 (eToro Test demo with 2 open positions, T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. App backup 12:00 fine. Nothing changed. Next 6-hour summary due after 13:12.

### 2026-12-14 13:1x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up 16 h), no WARN or ERROR lines, no orders, fills, closes or stream drops in the 70 min; only UI traffic (200s), scanner runs, history sync (1 real / 8 demo, matching ours) and the 13:00 app backup. Trading check exit 3 (eToro Live Account and T212 Test agents running with LSE open until 16:30 UTC, eToro Test demo with 2 open positions); nothing waiting to deploy. Nothing changed.
- Summary 07:12–13:15 (full text in `.watcher/summaries/20261214T131514Z.md`): 0.32.0 healthy, no ERRORs, two D84 recovered closes at 08:03 (one `close_order_info` 404, candidate 9), short stream drops only; nothing fixed or deployed. Waiting for the owner: candidate 6 and the watcher's tokens.

### 2026-12-14 13:4x UTC — hourly pass
- Stack restarted at 13:47 (app, MariaDB, Mailpit all up 12 s, healthy; cause unknown, as on 12-11 and 12-13; live agent paused by design on restart). Only the expected REAL_TRADING=on start-up warning; no ERRORs, no orders. Trading check exit 3 (eToro Test demo with 2 open positions, T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Nothing changed. Next 6-hour summary due after 19:15.

### 2026-12-14 14:4x UTC — hourly pass
- 0.32.0 healthy (app up ~1 h since the 13:47 restart), no ERRORs. Trading check exit 3 (eToro Live Account 2 open positions, eToro Test demo 5, T212 Test agent running; LSE open until 16:30 UTC); nothing waiting to deploy. NYSE-open burst 14:30–14:47: 5 real opens (audit warns), `order_lookup` 404s on real and demo (candidate 7), candle/search rate limits handled (candidate 12), `readAgentState` deadline on live 14:34, 14:39, 14:44 and demo 14:39 (candidate 10, fails closed). New: one supervisor "order is no longer partially_filled: conflict" on a real open at 14:31 (candidate 16). TLS noise (candidate 2). Nothing changed (order flow). Next 6-hour summary due after 19:15.

### 2026-12-14 15:4x UTC — hourly pass
- 0.32.0 healthy (app up ~2 h), no ERRORs. Trading check exit 3 (eToro Live Account 2 open positions, eToro Test demo 6, T212 Test agent running; LSE open until 16:30 UTC); nothing waiting to deploy. Window 14:39–15:48: 3 real opens (14:42, 14:46, 15:00, 15:05 audit warns; 4 in total), one demo `close_order_info` 404 at 15:32 (candidate 9), demo `order_lookup` 404s 14:51 x2, 14:52 (candidate 7), T212 order/cancel 404s 15:00 and 15:33 (candidate 8), `readAgentState` deadline about every 5 min on live and demo (candidate 10, fails closed), market_data rate limits (candles, rates, search, screen; retry 25–56 s) roughly every minute since the US open (candidate 12, handled but now continuous). All order flow or already known; nothing changed. Next 6-hour summary due after 19:15.

### 2026-12-14 16:4x UTC — hourly pass
- 0.32.0 healthy (app up ~3 h), no ERRORs. Trading check exit 3 (eToro Live Account 5 open positions, eToro Test demo 9, T212 Test 1 order in flight; LSE open until 16:30, NYSE open); nothing waiting to deploy. Window 15:39–16:48: 6 real opens (16:18, 16:26, 16:31, 16:35, 16:41, 16:48; audit warns only), one demo `order_lookup` 404 at 16:46 (candidate 7), one T212 order 404 at 16:25 (candidate 8), `readAgentState` deadline on live 16:19 and 16:39 (candidate 10, fails closed), market_data rate limits (candles, rates, search, screen; retry 14–56 s) about every minute (candidate 12, handled, still continuous). Nothing changed (order flow). Next 6-hour summary due after 19:15.

### 2026-12-14 17:5x UTC — hourly pass
- 0.32.0 healthy (app up ~4 h), no ERRORs. Trading check exit 3 (eToro Live Account 4 open positions, eToro Test demo 11, T212 Test agent running; NYSE open until 21:00); nothing waiting to deploy. Window 16:40–17:48: 7 real opens (audit warns only), `order_lookup` 404s on demo 16:46, 16:50, 17:17 and real 17:16 x2, 17:26 (candidate 7), T212 market_order 400s at 17:10, 17:20, 17:25 and order/cancel 404s at 17:27 (candidate 8; the 400s are worth a look by the owner), `readAgentState` deadline on live about every 5 min and demo 16:54, 16:59 (candidate 10, fails closed), two candles request timeouts on live 17:04 and 17:24, market_data rate limits roughly every minute (candidate 12, handled). Nothing changed (order flow). Next 6-hour summary due after 19:15.

### 2026-12-14 18:5x UTC — hourly pass
- 0.32.0 healthy (app up ~5 h), no ERRORs. Trading check exit 3 (eToro Live Account 3 open positions, eToro Test demo 10, T212 Test agent running; NYSE open until 21:00); nothing waiting to deploy. Window 17:40–18:47: one real open at 17:52 (audit warn only), one `readAgentState` failure at 18:09 ("treated as stopped", tick had errors; candidate 10, fails closed), otherwise only market_data rate limits (candles, rates, search; about every minute, candidate 12, handled). No 404s, no T212 400s, no stream drops this window. App backup 18:00 fine. Nothing changed (order flow). Next 6-hour summary due after 19:15.

### 2026-12-14 19:5x UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (app up ~6 h), no ERRORs, no orders, no 404s. Trading check exit 3 (eToro Live Account 2 open positions, eToro Test demo 5, T212 Test agent running; NYSE open until 21:00); nothing waiting to deploy. Window 18:40–19:50: only market_data rate limits (candidate 12, handled), one 1 s demo stream drop at 19:15 (reconnected), scanner, history sync and the 19:00 app backup fine. Nothing changed.
- Summary 13:15–19:50 (full text in `.watcher/summaries/20261214T195007Z.md`): 0.32.0 healthy, stack restart 13:47, NYSE-open real opens filled, no ERRORs; candidates 7–10, 12, 16 recurring (order flow, left alone); nothing fixed or deployed. Waiting for the owner: candidate 6, a look at the T212 `market_order` 400s (17:10–17:25, candidate 8) and the watcher's tokens.

### 2026-12-14 20:5x UTC — hourly pass
- 0.32.0 healthy (app up ~7 h), no ERRORs. Trading check exit 3 (eToro Live Account and T212 Test agents running, NYSE open until 21:00; eToro Test demo 4 open positions); nothing waiting to deploy. Window 19:40–20:50: market_data rate limits (candle/search, handled, candidate 12), scanner, history sync and the 20:00 app backup fine. Session flatten at 20:50: two real closes (one at no loss, P&L $0.01, D84 rule) both filled within 20 s; each followed by a `close_order_info` 404 and "supervisor pass had errors" (candidate 9, order flow, left alone). Nothing changed. Next 6-hour summary due after 01:50.

### 2026-12-14 21:2x UTC — hourly pass
- 0.32.0 healthy (app up 8 h), no ERRORs. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Window 20:15–21:25: session flatten 20:50 (two real closes, D84 rule) and 20:55 (demo), each followed by `close_order_info` 404s and "supervisor pass had errors" (candidate 9, left alone); two candles rate limits (handled, candidate 12); one demo portfolio (pnl) request deadline at 21:22 (one-off, fails closed). App backup 21:00 fine. Nothing changed. Next 6-hour summary due after 01:50.

### 2026-12-14 22:5x UTC — hourly pass
- 0.32.0 healthy (app up 9 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Quiet hour: history syncs, 22:00 app backup, learning hub upload and trading statements mail fine. Research runs at 22:02 logged `failed:true` on live and demo (no WARN; worth a look if it recurs). Nothing changed. Next 6-hour summary due after 01:50.

### 2026-12-14 23:5x UTC — hourly pass
- 0.32.0 healthy (app up 10 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Quiet hour: two 1 s demo stream drops (23:00, 23:51, reconnected), scanner, history sync, 23:00 app backup and learning hub upload fine. Nothing changed. Next 6-hour summary due after 01:50.

### 2026-12-15 00:5x UTC — hourly pass
- 0.32.0 healthy (app up 11 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Quiet hour: one 1 s demo stream drop (00:01, reconnected), scanner, history sync, 00:00 app backup, learning hub run and e-mail summary fine. Nothing changed. Next 6-hour summary due after 01:50.

### 2026-12-15 01:5x UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (app up 12 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Quiet hour: scanner, history sync, 01:00 app backup, learning hub run and T212 list refresh fine. Nothing changed.
- Summary 19:50–01:52 (full text in `.watcher/summaries/20261215T015224Z.md`): 0.32.0 healthy, no ERRORs; NYSE flatten closes at 20:50 with candidate 9 404s, research runs `failed:true` at 22:02 (watch if it recurs), short demo stream drops; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 `market_order` 400s (candidate 8) and the watcher tokens.

### 2026-12-15 02:5x UTC — hourly pass
- 0.32.0 healthy (app up 13 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Quiet hour: two demo stream drops (02:09, 02:17 Cloudflare proxy restart; both reconnected in about 1 s), scanner, history sync, 02:00 app backup and learning hub run fine. Nothing changed. Next 6-hour summary due after 07:50.

### 2026-12-15 03:5x UTC — hourly pass
- 0.32.0 healthy (app up 14 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Quiet hour: two 1 s demo stream drops (03:07, reconnected), scanner, history sync, 03:00 app backup and learning hub run fine. Nothing changed. Next 6-hour summary due after 07:50.

### 2026-12-15 04:5x UTC — hourly pass
- 0.32.0 healthy (app up 15 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Quiet hour: one 1 s demo stream drop (04:23, reconnected), scanner, history sync, 04:00 app backup and learning hub run fine. Watcher container root disk is full again (0 free; repo volume 12 GB free), so tool output can be cut short (as on 12-12). Nothing changed. Next 6-hour summary due after 07:50.

### 2026-12-15 05:5x UTC — hourly pass
- 0.32.0 healthy (app up 16 h), no WARN or ERROR lines in the last 70 min, no orders. Trading check exit 0 (not trading, 3 accounts; ASX session over); nothing waiting to deploy. Quiet hour. Nothing changed. Next 6-hour summary due after 07:50.

### 2026-12-15 06:5x UTC — hourly pass
- 0.32.0 healthy (app up 17 h), no ERRORs, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Quiet hour: one 1 s demo stream drop (06:22, reconnected), history sync, 06:00 app backup and learning hub run fine. Nothing changed. Next 6-hour summary due after 07:50.

### 2026-12-15 07:5x UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (app up 18 h), no WARN or ERROR lines in the last 70 min, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Quiet hour: history syncs, 07:00 app backup and learning hub run fine. Nothing changed.
- Summary 01:52–07:54 (full text in `.watcher/summaries/20261215T075420Z.md`): 0.32.0 healthy, ASX agents ran until 05:00, no ERRORs or orders, short demo stream drops; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 400s (candidate 8) and the watcher tokens.

### 2026-12-15 08:5x UTC — hourly pass
- 0.32.0 healthy (app up 19 h), no WARN or ERROR lines in the last 70 min, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Quiet hour: scanner, history syncs, 08:00 app backup and learning hub run fine; one logged-out browser hit `/auth/me` with 401 at 08:23 (sign-in page load). Watcher container disk full (0 MB free), tool output may be cut short. Nothing changed. Next 6-hour summary due after 13:54.

### 2026-12-15 09:5x UTC — hourly pass
- 0.32.0 healthy (app up 20 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. One WARN: T212 supervisor pass had errors at 09:45 ("Trading 212 positions: HTTP 520", a Cloudflare-side error, one-off, fails closed, next pass fine). Scanner, history syncs, 09:00 app backup and learning hub run fine. Watcher container disk still full (0 MB free). Nothing changed. Next 6-hour summary due after 13:54.

### 2026-12-15 10:5x UTC — hourly pass
- 0.32.0 healthy (app up 21 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Only WARN in the window is the 09:45 T212 HTTP 520 already noted (one-off, no repeat). Scanner, history syncs, 10:00 app backup and learning hub run fine. Watcher container disk still full (0 MB free; repo volume 11 GB free). Nothing changed. Next 6-hour summary due after 13:54.

### 2026-12-15 11:5x UTC — hourly pass
- 0.32.0 healthy (app up 22 h), no WARN or ERROR lines in the last 70 min, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Quiet hour: scanner, history syncs, 11:00 app backup and learning hub run fine. Watcher container disk still full (0 MB free). Nothing changed. Next 6-hour summary due after 13:54.

### 2026-12-15 12:5x UTC — hourly pass
- 0.32.0 healthy (app up 23 h), no WARN or ERROR lines in the last 70 min, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Quiet hour: scanner, history syncs, 12:00 app backup, learning hub run and e-mail summary fine. At 12:49 a person signed in and used start-all (agents already running). Nothing changed. Next 6-hour summary due after 13:54.

### 2026-12-15 13:5x UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (app up 24 h), no WARN or ERROR lines in the last 70 min, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Quiet hour: scanner, history syncs, 13:00 app backup, learning hub run and T212 list refresh fine. The 12:49 sign-in and start-all appear in this window. Nothing changed.
- Summary 07:54–13:56 (full text in `.watcher/summaries/20261215T135623Z.md`): 0.32.0 healthy, LSE agents running, no ERRORs or orders, one T212 HTTP 520 at 09:45 (one-off, failed closed); nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 400s (candidate 8) and the watcher tokens.

### 2026-12-15 14:5x UTC — hourly pass
- 0.32.0 healthy (app up 25 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 13:47–14:56: no WARN until the US open at 14:30, then market_data rate limits (candles, search; retry 51–56 s) about every minute on live and demo (candidate 12, handled; scanner runs completed 38–39 reviewed). Scanner, history syncs, 14:00 app backup and learning hub run fine. Watcher disk full (0 MB free), tool output may be cut short. Nothing changed. Next 6-hour summary due after 19:56.

### 2026-12-15 15:5x UTC — hourly pass
- 0.32.0 healthy (app up 26 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 14:47–15:56: market_data rate limits (candles, search; retry 47–56 s) about every minute on live and demo (candidate 12, handled; scanner runs completed 38–39 reviewed). History syncs, 15:00 app backup and learning hub run fine. Nothing changed. Next 6-hour summary due after 19:56.

### 2026-12-15 16:5x UTC — hourly pass
- 0.32.0 healthy (app up 27 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 15:48–16:57: only market_data rate limits (candles, search; retry 49–56 s) about every minute (candidate 12, handled; scanner runs completed 37–39 reviewed, one watchlist entry removed at 16:33). History syncs, 16:00 app backup and learning hub run fine. Nothing changed. Next 6-hour summary due after 19:56.

### 2026-12-15 17:5x UTC — hourly pass
- 0.32.0 healthy (app up 28 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 16:48–17:58: only market_data rate limits (candles, search; retry 50–56 s) about every minute (candidate 12, handled; scanner runs completed 37–38 reviewed, nothing added). History syncs, 17:00 app backup and 17:27 learning hub run fine. Watcher disk full (0 MB free). Nothing changed. Next 6-hour summary due after 19:56.

### 2026-12-15 18:5x UTC — hourly pass
- 0.32.0 healthy (app up 29 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 17:48–18:58: only market_data rate limits (candles, search, one screen; retry 52–56 s) about every minute (candidate 12, handled; scanner runs completed 37–38 reviewed, nothing added), one 1 s demo stream drop at 18:08. History syncs, 18:00 app backup, 18:27 learning hub run and 18:40 e-mail summary fine. Nothing changed. Next 6-hour summary due after 19:56.

### 2026-12-15 19:5x UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (app up 30 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 18:50–19:58: only market_data rate limits (candles, search; retry 53–55 s) about every minute (candidate 12, handled; scanner runs completed 37–38 reviewed, nothing added). History syncs, 19:00 app backup and learning hub run fine; a logged-in session read `/risk/long-exits` at 19:08. Nothing changed.
- Summary 13:56–19:58 (full text in `.watcher/summaries/20261215T195830Z.md`): 0.32.0 healthy, LSE then NYSE agents running, no ERRORs or orders, candle rate limits handled, one 1 s stream drop; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 400s (candidate 8) and the watcher tokens.

### 2026-12-15 20:5x UTC — hourly pass
- 0.32.0 healthy (app up 31 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 19:50–20:57: only market_data rate limits (candles, search; retry 51–56 s, then 1 s every 5 min on demo after 20:30) (candidate 12, handled; scanner runs completed 37–38 reviewed, nothing added). History syncs, 20:00 app backup and 20:27 learning hub run fine. Nothing changed. Next 6-hour summary due after 01:58.

### 2026-12-15 21:5x UTC — hourly pass
- 0.32.0 healthy (app up 32 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts; NYSE closed). Window 20:50–21:50: history syncs, scanner runs, 21:00 app backup, learning hub and post-close learning (0 outcomes) fine; one public-sources read with 1 error (watch). Nothing waiting to deploy. Nothing changed. Next 6-hour summary due after 01:58.

### 2026-12-15 22:5x UTC — hourly pass
- 0.32.0 healthy (app up 33 h), no ERRORs, no orders. Trading check exit 0 (not trading, 3 accounts). Window 21:50–22:50: one 1 s demo stream drop at 22:16 (reconnected); research runs `failed:true` at 22:02 again (watch, as at 22:02 yesterday); history syncs, 22:00 app backup, mail and learning hub fine. Nothing waiting to deploy. Nothing changed. Next 6-hour summary due after 01:58.

### 2026-12-16 00:0x UTC — hourly pass
- 0.32.0 healthy (app up 34 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Window 22:50–00:00: scanner runs, history syncs, 23:00 app backup and learning hub fine. Nothing changed. Next 6-hour summary due after 01:58.

### 2026-12-16 01:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 35 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Window 23:52–00:57: scanner runs, history syncs, 00:00 app backup, learning hub and 00:40 mail fine. Nothing changed. Next 6-hour summary due after 01:58.

### 2026-12-16 02:0x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up 36 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Window 00:52–01:57: scanner runs, history syncs, 01:00 app backup, 01:27 learning hub and 01:47 T212 list refresh fine. The watcher disk is full (0 MB free; `/` overlay 100 %), so tool output may be cut short and `make check` would probably fail; nothing to fix this pass anyway. Nothing changed.
- Summary 19:58–02:00 (full text in `.watcher/summaries/20261216T020000Z.md`): 0.32.0 healthy, NYSE then ASX agents running, no ERRORs or orders, one 1 s stream drop (22:16), research `failed:true` at 22:02 (watch); nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 400s (candidate 8), the watcher tokens, and free disk space for the watcher container.

### 2026-12-16 03:0x UTC — hourly pass
- 0.32.0 healthy (app up 37 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Window 01:50–03:01: a short burst of eToro network trouble: paired demo/real portfolio "unexpected EOF" at 02:04, stream ping timeouts at 02:47, 02:48 and 03:01 (reconnected in 1–2 s), paired portfolio "context deadline exceeded" at 03:01, one T212 positions timeout at 02:48 and one T212 rate-limit hit (handled). All read paths, fail closed, no order affected. Nothing changed. Next 6-hour summary due after 08:00.

### 2026-12-16 04:0x UTC — hourly pass
- 0.32.0 healthy (app up 38 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account and eToro Test demo agents running, ASX open until 05:00 UTC); nothing waiting to deploy. Window 02:52–04:00: one network outage 03:01–03:08 (eToro and T212 requests timing out: portfolio, candles, search, stream dial "i/o timeout" on DNS lookup and "TLS handshake timeout", T212 positions; two "equity snapshot failed" and three "supervisor pass had errors" at 03:05–03:07), fully recovered by 03:08 (stream reconnected, scanner runs and history syncs normal after). Looks like the container's DNS/network, not eToro (candidate 10 family); every failure was a read, fail closed, no order affected. One 1 s stream drop at 03:43. 03:00 and 04:00 backups fine. Nothing changed. Next 6-hour summary due after 08:00.

### 2026-12-16 05:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 39 h), no ERRORs, no orders. Trading check exit 0 (not trading, 3 accounts; ASX agents stopped). Window 03:52–05:00: one paired demo/real portfolio "unexpected EOF" at 04:44 (read path, fails closed, next calls fine); scanner runs, history syncs, 04:00 and 05:00 app backups and learning hub fine. Nothing waiting to deploy. Nothing changed. Next 6-hour summary due after 08:00.

### 2026-12-16 06:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 40 h), no ERRORs, no orders, trading check exit 0 (not trading, 3 accounts). Window 04:57–06:00: two 1–2 s demo stream drops (05:38, 05:40, reconnected), history syncs, 05:00 and 06:00 backups, learning hub fine. Nothing waiting to deploy. Nothing changed. Next 6-hour summary due after 08:00.

### 2026-12-16 07:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 41 h), no WARN or ERROR lines, no orders, trading check exit 0 (not trading, 3 accounts). Window 05:52–07:00: history syncs, 06:27 learning hub run, 06:00 and 07:00 backups fine. Nothing waiting to deploy. Nothing changed. Next 6-hour summary due after 08:00.

### 2026-12-16 08:0x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up 42 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 06:53–08:03: history syncs, 07:00 and 08:00 backups, 07:27 learning hub, 08:02 scanner runs fine. Nothing changed.
- Summary 02:00–08:04 (full text in `.watcher/summaries/20261216T080400Z.md`): 0.32.0 healthy, no ERRORs or orders, one network outage 03:01–03:08 (reads only, recovered), short stream drops; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 400s (candidate 8), the watcher tokens, and free disk space for the watcher container.

### 2026-12-16 09:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 43 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 08:00–09:02: history syncs, 08:00 and 09:00 backups, 08:32 learning hub, scanner runs fine; owner logged in at 08:24 (all 200). Nothing changed. Next 6-hour summary due after 14:04.

### 2026-12-16 10:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 44 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 08:57–10:02: one 1 s demo stream drop (09:56, reconnected), TLS handshake noise and an unauthenticated page load at 09:09 (401 on auth/me, normal), history syncs, 09:00 and 10:00 backups, 09:32 learning hub, scanner runs fine. Nothing changed. Next 6-hour summary due after 14:04.

### 2026-12-16 11:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 45 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 09:56–11:02: two 1 s demo stream drops (09:56, 10:26, reconnected), history syncs, 10:00 and 11:00 backups, 10:32 learning hub, scanner runs fine. Nothing changed. Next 6-hour summary due after 14:04.

### 2026-12-16 12:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 46 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 10:57–12:02: history syncs, 11:00 and 12:00 backups, 11:32 learning hub, scanner runs fine. Nothing changed. Next 6-hour summary due after 14:04.

### 2026-12-16 13:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 47 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 11:57–13:02: history syncs, 12:00 and 13:00 backups, 12:32 learning hub, scanner runs fine. Nothing changed. Next 6-hour summary due after 14:04.

### 2026-12-16 14:0x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up 48 h), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 12:57–14:02: one 1 s demo stream drop (13:11, reconnected), history syncs, 13:00 and 14:00 backups, 13:32 learning hub, scanner runs fine. Nothing changed.
- Summary 08:04–14:05 (full text in `.watcher/summaries/20261216T140500Z.md`): 0.32.0 healthy, no ERRORs or orders, three 1 s demo stream drops; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 400s (candidate 8), the watcher tokens, free disk space for the watcher container.

### 2026-12-16 15:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 d), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 13:57–15:05: candle/search rate limits (candidate 12) from the US open at 14:30, retries 51–57 s, handled; history syncs, 14:00 and 15:00 backups, 14:32 learning hub, scanner runs fine. Nothing changed. Next 6-hour summary due after 20:05.

### 2026-12-16 16:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 d), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 14:56–16:06: candle/search/screen rate limits (candidate 12) every minute or so, retries 42–58 s, handled; history syncs, 15:00 and 16:00 backups, 15:32 learning hub, scanner runs fine. Nothing changed. Next 6-hour summary due after 20:05.

### 2026-12-16 17:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 d), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 15:57–17:06: candle/search/screen rate limits (candidate 12) every minute or so, retries 51–58 s, handled; history syncs, 16:00 and 17:00 backups, 16:32 learning hub, scanner runs fine. Nothing changed. Next 6-hour summary due after 20:05.

### 2026-12-16 18:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 d), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 16:57–18:06: candle/search rate limits (candidate 12) every minute or so, retries 51–58 s, handled; history syncs, 17:00 and 18:00 backups, 17:32 learning hub, scanner runs fine. Nothing changed. Next 6-hour summary due after 20:05.

### 2026-12-16 19:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 d), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 17:57–19:06: candle/search/screen rate limits (candidate 12) every minute or so, retries 51–58 s, one costs limit (1 s), handled; history syncs, 18:00 and 19:00 backups, 18:32 learning hub, scanner runs fine. Nothing changed. Next 6-hour summary due after 20:05.

### 2026-12-16 20:0x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up 2 d), no ERRORs, no orders. Trading check exit 3 (eToro Live Account, eToro Test and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 18:58–20:07: candle/search/rates rate limits (candidate 12) every minute or so, retries 51–57 s, handled; history syncs, 19:00 and 20:00 backups, 19:32 learning hub, scanner runs fine. Nothing changed.
- Summary 14:05–20:08 (full text in `.watcher/summaries/20261216T200800Z.md`): 0.32.0 healthy, no ERRORs or orders, rate limits handled; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container.

### 2026-12-16 21:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 d), no ERRORs, no orders. Trading check exit 0 (nothing trading, 3 accounts; NYSE session over at 21:00); nothing waiting to deploy. Window 19:58–21:06: candle/search/screen rate limits (candidate 12) until 20:26, then only 1 s candle hits on demo, handled; history syncs, 20:00 and 21:00 backups, 20:32 learning hub, scanner runs fine. Nothing changed. Next 6-hour summary due after 02:08.

### 2026-12-16 21:3x UTC — hourly pass
- App container restarted at 21:24 (0.32.0 build 370, whole stack up 10 s at check time; cause unknown, same as 2026-12-11 22:15 and 2026-12-14 ~21:07: candidate for the owner). Clean start: 3 accounts reconciled, live agent paused by design (OD26), demo and T212 agents resumed running. No ERRORs, no orders. Trading check exit 0 (nothing trading). Window before the restart (20:15–21:06): candle/search rate limits until 20:27 then 1 s hits, handled; backups and history syncs fine. Nothing waiting to deploy. Nothing changed.

### 2026-12-16 22:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 1 h since the 21:24 restart), no WARN or ERROR lines, no orders. Trading check exit 0 (nothing trading, 3 accounts; markets shut except ASX later). Window 21:24–22:11: demo and T212 agents running, live agent paused (OD26); history syncs, 22:00 backup, learning runs, 22:04 research runs `failed:true` on live and demo (same as 22:02 yesterday, watch). One public-sources read with 1 error at 21:31. Nothing waiting to deploy. Nothing changed. Next 6-hour summary due after 02:08.

### 2026-12-16 23:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Window 22:26–23:25: history syncs, 23:00 backup, scanner runs every 5 min, 22:31 statements mailed, 22:34 learning run, all fine. Nothing changed. Next 6-hour summary due after 02:08.

### 2026-12-17 00:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 3 h), no ERRORs, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Window 23:19–00:24: two 1 s demo stream drops (23:36, 00:13), reconnected; history syncs, 00:00 backup, 23:34 learning run, scanner runs every 5 min, all fine. Nothing changed. Next 6-hour summary due after 02:08.

### 2026-12-17 01:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 4 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Window 00:19–01:24: history syncs, 00:40 statements mailed, 01:00 backup, scanner runs every 5 min, all fine. Nothing changed. Next 6-hour summary due after 02:08.

### 2026-12-17 02:2x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up 5 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy, so no deploy. Window 01:19–02:24: history syncs, 02:00 backup, scanner runs every 5 min, all fine. Nothing changed.
- Summary 20:08–02:27 (full text in `.watcher/summaries/20261217T022700Z.md`): 0.32.0 healthy, app container restarted 21:24 (cause unknown, clean start), no ERRORs or orders, two 1 s demo stream drops, research `failed:true` at 22:04 (watch); nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container, the cause of the evening restarts.

### 2026-12-17 03:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 6 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Window 02:19–03:24: history syncs, 03:00 backup, scanner runs every 5 min, all fine. Nothing changed. Next 6-hour summary due after 08:27.

### 2026-12-17 04:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 7 h), no ERRORs, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Window 03:19–04:26: one 1 s demo stream drop (04:01), reconnected; history syncs, 04:00 backup, scanner runs every 5 min, all fine. Nothing changed. Next 6-hour summary due after 08:27.

### 2026-12-17 05:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 8 h), no ERRORs, no orders. Trading check exit 0 (nothing trading, 3 accounts; ASX session over); nothing waiting to deploy. Window 04:19–05:26: one 1 s demo stream drop (04:49), reconnected; history syncs, 05:00 backup, 05:01 public sources read with 1 error and statements mailed, scanner runs every 5 min, all fine. Nothing changed. Next 6-hour summary due after 08:27.

### 2026-12-17 06:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 9 h), no WARN or ERROR lines, no orders. Trading check exit 0 (nothing trading, 3 accounts); nothing waiting to deploy. Window 05:26–06:26: history syncs, 05:34 learning run, 06:01 backup, all fine. Nothing changed. Next 6-hour summary due after 08:27.

### 2026-12-17 07:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 10 h), no ERRORs, no orders. Trading check exit 0 (nothing trading, 3 accounts); nothing waiting to deploy. Window 06:26–07:27: two 1 s demo stream drops (06:56, 07:10), reconnected; history syncs, 06:34 learning run, 07:00 backup, all fine. Nothing changed. Next 6-hour summary due after 08:27.

### 2026-12-17 08:2x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up 11 h), no ERRORs, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy, so no deploy. Window 07:26–08:26: one 1 s demo stream drop (07:43), reconnected; history syncs, 07:34 learning run, 08:00 backup, scanner runs every 5 min (one real-account scan removed 4 entries at 08:04), all fine. Nothing changed.
- Summary 02:27–08:28 (full text in `.watcher/summaries/20261217T082801Z.md`): 0.32.0 healthy, no ERRORs or orders, four 1 s demo stream drops; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container, the cause of the evening restarts.

### 2026-12-17 09:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 12 h), no ERRORs, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 08:19–09:26: one 1 s demo stream drop (08:49), reconnected; history syncs, 09:00 backup, 09:25 T212 list refresh, scanner runs every 5 min, all fine. Nothing changed. Next 6-hour summary due after 14:28.

### 2026-12-17 10:2x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 13 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 09:19–10:26: history syncs, 10:00 backup, scanner runs every 5 min, a logged-in admin session in the UI (all 200), all fine. Nothing changed. Next 6-hour summary due after 14:28.

### 2026-12-17 11:2x UTC — hourly pass (blind)
- Not watched: every Bash call failed with `EROFS: read-only file system, mkdir /tmp/claude-0/...` (the watcher container's temp dir is not writable, likely the full disk of candidate "watcher disk full"). So no `--status`, `--trading-check` or `docker logs`, and no commit or push possible; this note is left uncommitted for the next pass. Nothing changed, nothing deployed. Next 6-hour summary due after 14:28. Waiting for the owner: free disk space for the watcher container.

### 2026-12-17 12:4x UTC — hourly pass
- The stack (app, MariaDB, Mailpit) restarted at 12:42 (cause unknown, clean start; same pattern as the earlier restarts), so `docker logs --since 70m` shows only the start-up lines: REAL_TRADING=on warning, 3 accounts reconciled, demo and T212 agents back to `running`. 0.32.0 (build 370) healthy. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. No ERRORs, no orders seen. The watcher's own disk is still 100 % full (overlay 0 free; the Mac volume has 3.1 GB), the check warned of a full /tmp. Nothing changed. Next 6-hour summary due after 14:28.

### 2026-12-17 13:4x UTC — hourly pass
- Quiet: 0.32.0 (build 370) healthy, app up about 1 h (since the 12:42 restart), no WARN or ERROR lines apart from the start-up REAL_TRADING=on warning, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 12:42–13:42: scanner runs every 5 min, history syncs (12:44, 12:59, 13:14, 13:29), 13:00 backup, 13:37 learning run, all fine. Nothing changed. Next 6-hour summary due after 14:28.

### 2026-12-17 14:4x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up about 2 h since the 12:42 restart), no ERRORs, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy, so no deploy. Window 13:37–14:42: two 1 s eToro candle rate limits (14:31, 14:41, market_data quota, candidate 12) handled by the limiter; history syncs, 14:00 backup, 13:37 and 14:37 learning runs, scanner runs every 5 min (38–39 reviewed from 14:32), all fine. Nothing changed.
- Summary 08:28–14:43 (full text in `.watcher/summaries/20261217T144300Z.md`): 0.32.0 healthy, no ERRORs or orders, one blind pass (11:2x, watcher disk full), stack restart 12:42 (cause unknown); nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container, the cause of the unexplained restarts.

### 2026-12-17 15:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 3 h), no ERRORs, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Window 14:37–15:42: demo candle rate limits every 5 min from 14:41 (market_data quota, candidate 12, retry 1 s, handled), one 1 s demo stream drop at 15:17 (reconnected), history syncs, 15:00 backup, learning runs, scanner every 5 min, all fine. Nothing changed. Next 6-hour summary due after 20:43.

### 2026-12-17 17:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 5 h), no ERRORs, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 16:36–17:42: demo candle rate limits every 5 min (market_data quota, candidate 12, retry 1 s, handled), history syncs, 17:00 backup, learning runs, scanner every 5 min, all fine. Nothing changed. Next 6-hour summary due after 20:43.

### 2026-12-17 16:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 4 h), no ERRORs, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 15:36–16:42: demo candle rate limits every 5 min (market_data quota, candidate 12, retry 1 s, handled), one 1 s demo stream drop at 15:51 (reconnected), history syncs, 16:00 backup, learning runs, scanner every 5 min, all fine. The check warned that the volume under /tmp/claude-0 has 0 MB free (watcher disk full, owner action pending). Nothing changed. Next 6-hour summary due after 20:43.

### 2026-12-17 18:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 6 h), no ERRORs, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 17:36–18:44: demo candle rate limits every 5 min (market_data quota, candidate 12, retry 1 s, handled), one 1 s demo stream drop at 17:47 (reconnected), history syncs, 18:00 backup, learning runs, scanner every 5 min, all fine. Nothing changed. Next 6-hour summary due after 20:43.

### 2026-12-17 19:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 7 h), no ERRORs, no orders, no stream drops. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. Window 18:36–19:44: demo candle rate limits every 5 min (candidate 12, retry 1 s, handled), history syncs, 19:00 backup, learning runs, scanner every 5 min, all fine. Nothing changed. Next 6-hour summary due after 20:43.

### 2026-12-17 20:4x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up about 8 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy, so no deploy. Window 19:37–20:44: history syncs, 20:00 backup, learning runs, scanner every 5 min, all fine. Nothing changed.
- Summary 14:43–20:45 (full text in `.watcher/summaries/20261217T204500Z.md`): 0.32.0 healthy, no ERRORs or orders, candle rate limits handled, a few 1 s stream drops; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container, the cause of the unexplained restarts.

### 2026-12-17 21:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 9 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts; NYSE closed at 21:00); nothing waiting to deploy, so no deploy. Window 20:37–21:44: history syncs, 21:00 backup, 21:37 learning run and "learnt after the close" for 3 accounts, scanner every 5 min until 20:57, one public-sources read with 1 error (INFO, notes 0), mail sent. Nothing changed. Next 6-hour summary due after 02:45.

### 2026-12-17 22:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 10 h), no ERRORs, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. One WARN: a TLS handshake error at 22:44 from a browser (candidate 2), then a login and UI reads. Window 21:37–22:45: history syncs, 22:00 backup, 22:02 research runs `failed:true` (watch, same as previous nights), statements mailed, learning run. Nothing changed. Next 6-hour summary due after 02:45.

### 2026-12-17 23:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 11 h), no ERRORs, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy, so no deploy needed. Three WARNs: a TLS handshake error at 22:44 (candidate 2) and two 1 s demo stream drops (22:53, 23:20), both reconnected. 23:00 app backup fine. Nothing changed. Next 6-hour summary due after 02:45.

### 2026-12-18 00:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 12 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy, so no deploy. Window 23:37–00:44: history syncs, 00:00 backup, learning runs, scanner every 5 min, statements mailed, T212 list refreshed, all fine. Nothing changed. Next 6-hour summary due after 02:45.

### 2026-12-18 01:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 13 h), no ERRORs, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy, so no deploy. Two WARNs: one TLS handshake error at 01:03 (candidate 2) and one 1 s demo stream drop at 01:27 (reconnected). Window 00:37–01:44: history syncs, 01:00 backup, learning run, scanner every 5 min, statements mailed, all fine. Nothing changed. Next 6-hour summary due after 02:45.

### 2026-12-18 02:4x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up about 14 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy, so no deploy. Window 01:37–02:44: history syncs, 02:00 backup, learning runs, scanner every 5 min, all fine. Nothing changed.
- Summary 20:45–02:47 (full text in `.watcher/summaries/20261218T024704Z.md`): 0.32.0 healthy, demo agent in ASX, no ERRORs or orders, a few 1 s stream drops; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container, the cause of the unexplained restarts.

### 2026-12-18 03:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 15 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy, so no deploy. Window 02:42–03:47: history syncs, 03:00 backup, learning run, scanner every 5 min, mail sent, all fine. Nothing changed. Next 6-hour summary due after 08:47.

### 2026-12-18 04:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 16 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy, so no deploy. Window 03:42–04:47: history syncs, 04:00 backup, learning run, scanner every 5 min, all fine. The watcher's own temp volume reported 0 MB free during the pass (watcher disk full, known; owner to free space). Nothing changed. Next 6-hour summary due after 08:47.

### 2026-12-18 05:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 17 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts; ASX session over); nothing waiting to deploy, so no deploy. Window 04:42–05:44: history syncs, 05:00 backup, learning runs, scanner every 5 min until 04:57, mail sent, all fine. Nothing changed. Next 6-hour summary due after 08:47.

### 2026-12-18 06:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 18 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. Window 05:44–06:44: history syncs, 06:00 backup, learning run, all fine. Nothing changed. Next 6-hour summary due after 08:47.

### 2026-12-18 07:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 19 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. Window 06:44–07:44: history syncs, 07:00 backup, learning run, all fine. Nothing changed. Next 6-hour summary due after 08:47.

### 2026-12-18 08:4x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up about 20 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy, so no deploy. Window 07:44–08:47: history syncs, 08:00 backup, learning run, scanner every 5 min from 08:02, all fine. Nothing changed.
- Summary 02:47–08:49 (full text in `.watcher/summaries/20261218T084900Z.md`): 0.32.0 healthy, demo agent in ASX then LSE agents from 08:00, no ERRORs or orders; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container, the cause of the unexplained restarts.

### 2026-12-18 09:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 21 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy, so no deploy. Window 08:42–09:47: history syncs, 09:00 backup, learning run, scanner every 5 min, all fine. Nothing changed. Next 6-hour summary due after 14:49.

### 2026-12-18 10:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 22 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy, so no deploy. Window 09:42–10:47: history syncs, 10:00 backup, learning run, scanner every 5 min, all fine. Nothing changed. Next 6-hour summary due after 14:49.

### 2026-12-18 11:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 23 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy, so no deploy. Window 10:42–11:47: history syncs, 11:00 backup, learning run, scanner every 5 min, all fine. Nothing changed. Next 6-hour summary due after 14:49.

### 2026-12-18 12:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 24 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy, so no deploy. Window 11:42–12:47: history syncs, 12:00 backup, learning run, T212 list refresh, scanner every 5 min, all fine. Nothing changed. Next 6-hour summary due after 14:49.

### 2026-12-18 13:4x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 25 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy, so no deploy. Window 12:42–13:47: history syncs, 13:00 backup, learning run, T212 list refresh, scanner every 5 min, all fine. Nothing changed. Next 6-hour summary due after 14:49.

### 2026-12-18 14:5x UTC — hourly pass and 6-hour summary
- 0.32.0 healthy (app up about 26 h), no ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy, so no deploy. Only WARNs: demo candle rate limits (candidate 12) every 5 min from 14:31, retry after 1 s, handled.
- Summary 08:49–14:50 (full text in `.watcher/summaries/20261218T145000Z.md`): 0.32.0 healthy, demo/T212 agents in LSE, no ERRORs or orders; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container, the cause of the unexplained restarts.

### 2026-12-18 15:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 27 h), no ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy, so no deploy. Only WARNs: demo candle rate limits (candidate 12) every 5 min, retry after 1 s, handled. Next 6-hour summary due after 20:50.

### 2026-12-18 16:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 28 h), no ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy, so no deploy. Only WARNs: demo candle rate limits (candidate 12) every 5 min, retry after 1 s, handled. 16:00 backup, history syncs, scanner every 5 min fine. Next 6-hour summary due after 20:50.

### 2026-12-18 17:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 29 h), no ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy, so no deploy. Only WARNs: demo candle rate limits (candidate 12) every 5 min, retry after 1 s, handled. 17:00 backup, history syncs, learning run, scanner every 5 min fine. Next 6-hour summary due after 20:50.

### 2026-12-18 18:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 30 h), no ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy, so no deploy. Only WARNs: demo candle rate limits (candidate 12) every 5 min, retry after 1 s, handled. 18:00 backup, history syncs, learning run, scanner every 5 min fine. Next 6-hour summary due after 20:50.

### 2026-12-18 19:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 31 h), no ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy, so no deploy. Only WARNs: two demo candle rate limits (candidate 12, 18:56 and 19:41), retry after 1 s, handled. 19:00 backup, history syncs, learning run, scanner every 5 min fine. Next 6-hour summary due after 20:50.

### 2026-12-18 20:5x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up about 32 h), no ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy, so no deploy. Only WARNs: two demo candle rate limits (candidate 12, 19:56 and 20:06), retry after 1 s, handled. 20:00 backup, history syncs, learning run, scanner every 5 min fine.
- Summary 14:50–20:54 (full text in `.watcher/summaries/20261218T205417Z.md`): 0.32.0 healthy, demo/T212 agents in LSE then NYSE, no ERRORs or orders; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container, the cause of the unexplained restarts.

### 2026-12-18 21:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 33 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts; NYSE closed 21:00); nothing waiting to deploy, so no deploy. 21:00 backup, history syncs, scanner, post-close learning runs fine. Next 6-hour summary due after 02:54.

### 2026-12-18 22:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 34 h), no ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. One 1 s demo stream drop (22:27, reconnected). 22:00 backup, history syncs, statement mail, learning run fine. Next 6-hour summary due after 02:54.

### 2026-12-18 23:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up about 35 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. 23:00 backup, history syncs, learning run fine. Next 6-hour summary due after 02:54.

### 2026-12-19 18:5x UTC — hourly pass and 6-hour summary
- Entries for 2026-12-19 00:5x to 17:5x are missing (those passes left no notes). Now: 0.32.0 healthy (app up 2 days), trading check exit 0 (not trading, 3 accounts), no ERROR lines, no orders; nothing waiting to deploy. WARNs: two 1 s demo stream drops (18:22, 18:30), reconnected. At 17:56–17:57 five failed sign-ins (401) from 172.21.0.1, then two 429s from the login limiter, then a successful sign-in at 17:57 (limiter worked; most likely a mistyped password). 18:00 app backup fine.
- Summary 20:54–18:56 (full text in `.watcher/summaries/20261219T185622Z.md`): 0.32.0 healthy, nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container, the cause of the unexplained restarts.

### 2026-12-19 19:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 days), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. 19:00 backup, history syncs, learning run fine. Next 6-hour summary due after 00:56.

### 2026-12-19 20:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 days), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. 20:00 app backup, history syncs, learning run fine. Next 6-hour summary due after 00:56.

### 2026-12-19 23:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 days), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. 23:00 app backup, history syncs, learning run fine. (Notes for 21:5x and 22:5x are missing.) Next 6-hour summary due after 00:56.

### 2026-12-20 00:5x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (app up 2 days), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. 00:00 app backup, history syncs, learning run, T212 list refresh fine.
- Summary 18:56–00:57 (full text in `.watcher/summaries/20261220T005754Z.md`): 0.32.0 healthy, no ERRORs or orders, nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk space for the watcher container, the cause of the unexplained restarts.

### 2026-12-20 01:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 days), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. 01:00 app backup, history syncs, learning run fine; one public-sources read counted 1 error (01:19, not a trading path). Next 6-hour summary due after 06:57.

### 2026-12-20 02:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 days), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. 02:00 app backup, history syncs, learning run fine. Next 6-hour summary due after 06:57.

### 2026-12-20 03:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 days), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. 03:00 app backup, history syncs, learning run fine. Next 6-hour summary due after 06:57.

### 2026-12-20 04:5x UTC — hourly pass
- Quiet: 0.32.0 healthy (app up 2 days), no ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. One 1 s demo stream drop (04:06, reconnected). 04:00 app backup, history syncs, learning run fine. Next 6-hour summary due after 06:57.

### 2026-12-20 05:5x UTC — hourly pass (blind)
- Blind pass: every Bash call failed with `EROFS: read-only file system, mkdir /tmp/claude-0/...` (the watcher container's tool temp dir is not writable, likely the same full or read-only disk as before). `deploy.sh --status`, `--trading-check` and `docker logs` could not be run, so nothing was observed, fixed or deployed, and this note could not be committed (no git). Needs the owner: free disk space or restart the watcher container. Next 6-hour summary due after 06:57.

### 2026-12-20 06:5x UTC — hourly pass (blind, second in a row)
- Blind pass again: all Bash calls (`deploy.sh --status`, `--trading-check`, `docker logs`) failed with the same `EROFS: read-only file system, mkdir /tmp/claude-0/...`; a retry failed too. Nothing observed, fixed or deployed; no commit or push possible (this note and the 05:5x one are uncommitted in the working tree). No 6-hour summary written: no logs to base it on, and the clock could not be read. Needs the owner (already listed): free disk space or restart the watcher container so its tool temp dir is writable.

### 2026-12-20 07:5x UTC — hourly pass (blind, third in a row)
- Blind pass: every Bash call failed with `EROFS: read-only file system, mkdir /tmp/claude-0/...` (tried twice). Nothing observed, fixed, deployed or committed; the 05:5x, 06:5x and this note are uncommitted. No 6-hour summary (no logs to base it on; last row 2026-12-20 00:57). Waiting for the owner: restart the watcher container or free its disk so the tool temp dir is writable.

### 2026-12-20 08:0x UTC — hourly pass and 6-hour summary
- The watcher's tools work again. The whole stack (app, MariaDB, Mailpit) was restarted at about 08:04 (cause unknown, clean start; 0.32.0 build 370, demo stream connected, REAL_TRADING=on warning expected). Trading check exit 0 (not trading, 3 accounts). Nothing waiting to deploy, so no deploy. Log window holds only the start-up, so no orders or ERRORs; the app was only seconds old, health still "starting".
- Summary 00:57–08:05 (full text in `.watcher/summaries/20261220T080500Z.md`): 0.32.0 healthy, no ERRORs or orders, passes 05:5x–07:5x blind (watcher disk read-only), nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-20 09:0x UTC — hourly pass
- Quiet: 0.32.0 (build 370) healthy since the 08:04 restart, no ERRORs, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy, so no deploy. One 1 s demo stream drop (08:27, reconnected). History syncs, learning run and 09:00 app backup fine. Next 6-hour summary due after 14:05.

### 2026-12-20 10:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 2 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. History syncs, learning run, public-sources read (1 source error, noted only) and 10:00 app backup fine. Next 6-hour summary due after 14:05.

### 2026-12-20 11:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 3 h), no ERRORs, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. One 1 s demo stream drop (10:25, reconnected), history syncs, learning run and 11:00 app backup fine. Next 6-hour summary due after 14:05.

### 2026-12-20 12:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 4 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. History syncs, learning run and 12:00 app backup fine. Next 6-hour summary due after 14:05.

### 2026-12-20 13:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 5 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. History syncs, learning run and 13:00 app backup fine. Next 6-hour summary due after 14:05.

### 2026-12-20 14:0x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (up 6 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. History syncs, learning run (13:44), one public-sources read error (noted only) and 14:00 app backup fine.
- Summary 08:05–14:06 (full text in `.watcher/summaries/20261220T140600Z.md`): 0.32.0 healthy since the 08:04 restart, Sunday, not trading, no ERRORs or orders, two 1 s demo stream drops; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-20 15:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 7 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. History syncs, learning run (14:44) and 15:00 app backup fine; one unauthenticated page load at 14:56 (401 on auth/me, then public assets 200). Next 6-hour summary due after 20:06.

### 2026-12-20 16:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 8 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. History syncs, learning run (15:44) and 16:00 app backup fine. Next 6-hour summary due after 20:06.

### 2026-12-20 17:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 9 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. History syncs, learning run (16:44) and 17:00 app backup fine. Next 6-hour summary due after 20:06.

### 2026-12-20 18:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 10 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. History syncs, learning run (17:44), one public-sources read error (noted only) and 18:00 app backup fine. Next 6-hour summary due after 20:06.

### 2026-12-20 19:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 11 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. History syncs, learning run (18:44) and 19:00 app backup fine. Next 6-hour summary due after 20:06.

### 2026-12-20 20:0x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (up 12 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. History syncs, learning run (19:44), T212 instrument list refresh (20:04) and 20:00 app backup fine.
- Summary 14:06–20:07 (full text in `.watcher/summaries/20261220T200758Z.md`): 0.32.0 healthy, Sunday, not trading, no WARN or ERROR lines, no orders; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-20 21:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 13 h), no ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Only TLS handshake noise (candidate 2, 12 lines at 21:04–21:06). History syncs, learning run (20:44) and 21:00 app backup fine. Next 6-hour summary due after 02:07.

### 2026-12-20 22:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 14 h), no ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Only TLS handshake noise (candidate 2, about 24 lines 21:04–21:26) and one unauthenticated page load at 21:26 (401 on auth/me, then public assets 200). Research runs `failed:true` at 22:04 (watch, same as other nights). History syncs, learning run (21:44), one public-sources read error (noted only) and 22:00 app backup fine. Next 6-hour summary due after 02:07.

### 2026-12-20 23:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 15 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Research runs `failed:true` at 22:04 (watch, same as other nights). Scanner runs (23:04), history syncs and 23:00 app backup fine. Next 6-hour summary due after 02:07.

### 2026-12-21 00:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 16 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Scanner runs every 5 min, history syncs and 00:00 app backup fine. Next 6-hour summary due after 02:07.

### 2026-12-21 01:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 17 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Scanner runs every 5 min, history syncs, learning run (00:49), e-mail summary (00:40) and 01:00 app backup fine. Next 6-hour summary due after 02:07.

### 2026-12-21 02:0x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (up 18 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Scanner runs every 5 min, history syncs and 02:00 app backup fine.
- Summary 20:07–02:09 (full text in `.watcher/summaries/20261221T020951Z.md`): 0.32.0 healthy, demo agent running in ASX from about 23:00, no ERRORs or orders, TLS noise, research `failed:true` at 22:04 (watch); nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-21 03:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 19 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Scanner runs every 5 min, history syncs, learning run (02:49) and 03:00 app backup fine. Next 6-hour summary due after 08:09.

### 2026-12-21 04:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 20 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo agent running, ASX open until 05:00 UTC); nothing waiting to deploy. Scanner runs every 5 min, history syncs, learning run (03:49) and 04:00 app backup fine. Next 6-hour summary due after 08:09.

### 2026-12-21 05:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 21 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts; ASX session over). Nothing waiting to deploy. Scanner runs every 5 min, history syncs, learning run (04:49) and 05:00 app backup fine. Next 6-hour summary due after 08:09.

### 2026-12-21 06:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 22 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts). Nothing waiting to deploy. History syncs, learning run (05:49), mail sent and 06:00 app backup fine. Next 6-hour summary due after 08:09.

### 2026-12-21 07:0x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 23 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts). Nothing waiting to deploy. History syncs, learning run (06:49) and 07:00 app backup fine. Next 6-hour summary due after 08:09.

### 2026-12-21 08:1x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (up 24 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner runs every 5 min, history syncs, learning run (07:49), T212 instrument list refresh (08:04) and 08:00 app backup fine.
- Summary 02:09–08:11 (full text in `.watcher/summaries/20261221T081138Z.md`): 0.32.0 healthy, demo agent in ASX until 05:00 then demo/T212 agents in LSE from 08:00, no WARN/ERROR lines or orders; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-21 09:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 25 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner runs every 5 min, history syncs, learning run (08:49) and 09:00 app backup fine. Next 6-hour summary due after 14:11.

### 2026-12-21 10:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 26 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner runs every 5 min, history syncs, learning run (09:49) and 10:00 app backup fine. Next 6-hour summary due after 14:11.

### 2026-12-21 11:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 27 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner runs every 5 min, history syncs and 11:00 app backup fine. Next 6-hour summary due after 14:11.

### 2026-12-21 12:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 28 h), one WARN (1 s demo eToro stream drop at 11:24, reconnected), no ERRORs, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. 12:00 app backup fine. Next 6-hour summary due after 14:11.

### 2026-12-21 13:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 29 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner runs every 5 min and 13:00 app backup fine. Next 6-hour summary due after 14:11.

### 2026-12-21 14:1x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (up 30 h), no WARN or ERROR lines, no orders. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner runs every 5 min, history syncs and 14:00 app backup fine.
- Summary 08:11–14:14 (full text in `.watcher/summaries/20261221T141405Z.md`): 0.32.0 healthy, demo/T212 agents in LSE, no ERRORs or orders, one 1 s demo stream drop (11:24); nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-21 15:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 31 h), no ERRORs, no orders. 12 WARNs, all eToro candle rate limits on the demo account (candidate 12) every 5 min from 14:35, retry-after 1–4 s, handled. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. 15:00 app backup fine. Next 6-hour summary due after 20:14.

### 2026-12-21 16:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 32 h), no ERRORs, no orders. 19 WARNs, all eToro candle rate limits on the demo account (candidate 12) every 5 min (plus a 1 s retry a minute later), retry-after 1–4 s, handled. Trading check exit 3 (eToro Test demo and T212 Test agents running, LSE open until 16:30 UTC); nothing waiting to deploy. 16:00 app backup fine. Next 6-hour summary due after 20:14.

### 2026-12-21 17:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 33 h), no ERRORs, no orders. 22 WARNs, all eToro candle rate limits on the demo account (candidate 12), retry-after 1–4 s, handled. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. 17:00 app backup fine. Next 6-hour summary due after 20:14.

### 2026-12-21 18:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 34 h), no ERRORs, no orders. 29 WARNs, all eToro candle rate limits on the demo account (candidate 12), retry-after 1–4 s, handled. Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. 18:00 app backup fine. Next 6-hour summary due after 20:14.

### 2026-12-21 19:1x UTC — hourly pass
- Quiet: 0.32.0 healthy (up 35 h), no ERRORs, no orders. 30 WARNs: 29 eToro candle rate limits on the demo account (candidate 12), retry-after 1–4 s, handled, plus one 1 s eToro stream drop (18:52, reconnected). Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. 19:00 app backup fine. Next 6-hour summary due after 20:14.

### 2026-12-21 20:1x UTC — hourly pass and 6-hour summary
- Quiet: 0.32.0 healthy (up 36 h), no ERRORs, no orders. 31 WARNs: 30 eToro candle rate limits on the demo account (candidate 12), retry-after 1–4 s, handled, plus one 1 s eToro stream drop (20:08, ping timeout, reconnected). Trading check exit 3 (eToro Test demo and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy. 20:00 app backup fine.
- Summary 14:14–20:16 (full text in `.watcher/summaries/20261221T201607Z.md`): 0.32.0 healthy, demo/T212 agents in LSE then NYSE, no ERRORs or orders, candle rate limits handled, two 1 s stream drops; nothing fixed or deployed. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-21 21:1x UTC — hourly pass
- Owner deployed 0.33.0 (build 605, R119 Finnhub) at 21:02; healthy, 3 accounts reconciled, demo and T212 agents resumed (running) after the restart, T212 list refreshed. No ERRORs, no orders. WARNs: the expected REAL_TRADING=on start-up warning and one T212 rate limit on account summary at start-up (candidate 1, handled). One unauthenticated GET /knowledge/finnhub (401) at 21:02, a tab loaded before sign-in. Trading check exit 0 (not trading, NYSE shut); nothing waiting to deploy. 21:00 app backup fine. Next 6-hour summary due after 02:16.

### 2026-12-21 22:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy for about an hour, no WARN or ERROR lines, no orders (only the 21:37 "learnt after the close" lines). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. 22:00 app backup fine. Next 6-hour summary due after 02:16.

### 2026-12-21 23:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 h), no WARN or ERROR lines, no orders. A tab's session expired at 23:01 (two 401s, then the login page loaded; no repeat polling). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. 23:00 app backup fine. Next 6-hour summary due after 02:16.

### 2026-12-22 00:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 3 h), no WARN or ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. 00:00 app backup fine. Next 6-hour summary due after 02:16.

### 2026-12-22 01:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 4 h), no WARN or ERROR lines, no orders, scanner and history sync fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. 01:00 app backup fine. Next 6-hour summary due after 02:16.

### 2026-12-22 02:2x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 5 h), no WARN or ERROR lines, no orders, scanner and history sync fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. 02:00 app backup fine.
- Summary 20:16–02:20 (full text in `.watcher/summaries/20261222T022000Z.md`): owner deployed 0.33.0 (build 605) at 21:02, healthy since, no WARN/ERROR lines or orders after the restart; nothing fixed or deployed by the watcher. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-22 03:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 6 h), no WARN or ERROR lines, no orders, scanner and history sync fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. 03:00 app backup fine. Next 6-hour summary due after 08:20.

### 2026-12-22 04:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 7 h), no ERRORs, no orders, scanner and history sync fine. One WARN: a demo portfolio read failed "unexpected EOF" at 03:38 (one-off dropped connection, no repeat). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. 04:00 app backup fine. Next 6-hour summary due after 08:20.

### 2026-12-22 05:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 8 h), no WARN or ERROR lines, no orders, scanner and history sync fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. 05:00 app backup fine. Next 6-hour summary due after 08:20.

### 2026-12-22 06:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 9 h), no WARN or ERROR lines, no orders, history sync, learning hub run and 06:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 08:20.

### 2026-12-22 07:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 10 h), no WARN or ERROR lines, no orders, history sync, learning hub run and 07:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 08:20.

### 2026-12-22 08:2x UTC — hourly pass and 6-hour summary
- 0.33.0 (build 605) healthy (up 11 h), no ERRORs, no orders, scanner, history sync and 08:00 app backup fine. One 1 s demo stream drop at 07:33 (recovered). Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy.
- Summary 02:20–08:20 (full text in `.watcher/summaries/20261222T082000Z.md`): quiet; one demo "unexpected EOF" (03:38) and one stream drop, both recovered; nothing fixed or deployed by the watcher. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-22 09:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 12 h), no WARN or ERROR lines, no orders, scanner, history sync, learning hub run, T212 instrument refresh and 09:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:20.

### 2026-12-22 10:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 13 h), no ERRORs, no orders, scanner, history sync and 10:00 app backup fine. Two WARNs at 09:35 (T212 overview read: one `context canceled` from an abandoned browser request, then one handled T212 account_summary rate limit, 15 s). Trading check exit 3 (demo and T212 agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:20.

### 2026-12-22 11:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 14 h), no WARN or ERROR lines, no orders, scanner, history sync, learning hub run and 11:00 app backup fine. One unauthenticated `/auth/me` 401 at 11:11 (a page load before sign-in, normal). Trading check exit 3 (demo and T212 agents running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:20.

### 2026-12-22 12:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 15 h), no ERRORs, no orders, scanner, history sync, learning hub run and 12:00 app backup fine. One WARN: a 1 s demo stream drop at 11:42 (EOF, recovered). Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:20.

### 2026-12-22 13:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 16 h), no WARN or ERROR lines, no orders, scanner, history sync, learning hub run, e-mail summary and 13:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:20.

### 2026-12-22 14:2x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 17 h), no WARN or ERROR lines, no orders, scanner, history sync, learning hub run and 14:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy.
- Summary 08:20–14:21 (full text in `.watcher/summaries/20261222T142152Z.md`): quiet; two handled WARNs (09:35) and one 1 s demo stream drop (11:42); nothing fixed or deployed by the watcher. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-22 15:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 18 h), no WARN or ERROR lines, no orders, scanner, history sync, learning hub run and 15:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:21.

### 2026-12-22 16:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 19 h), no WARN or ERROR lines, no orders, scanner, history sync, learning hub run and 16:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:21.

### 2026-12-22 17:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 20 h), no WARN or ERROR lines, no orders, scanner, history sync, learning hub run and 17:00 app backup fine. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:21.

### 2026-12-22 18:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 21 h), no WARN or ERROR lines, no orders, scanner, history sync and 18:00 app backup fine. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:21.

### 2026-12-22 19:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 22 h), no WARN or ERROR lines, no orders, 19:00 app backup fine. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:21.

### 2026-12-22 20:2x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 23 h), no WARN or ERROR lines, no orders, scanner, history sync, learning hub run and 20:00 app backup fine. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy.
- Summary 14:21–20:23 (full text in `.watcher/summaries/20261222T202347Z.md`): quiet; no WARN/ERROR lines or orders; nothing fixed or deployed by the watcher. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-22 21:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 24 h), no WARN or ERROR lines, no orders, scanner, history sync, learning hub run, T212 instrument refresh and 21:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 02:23.

### 2026-12-22 22:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 25 h), no WARN or ERROR lines, no orders, history sync, post-close learning and 22:00 app backup fine; research run `failed:true` at 22:02 (watch, as on earlier nights). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 02:23.

### 2026-12-22 23:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 26 h), no ERROR lines, no orders; five TLS handshake WARNs at 22:25 (candidate 2, noise). Scanner, history sync, learning hub run, trading statements mail and 23:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 02:23.

### 2026-12-23 00:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 27 h), no WARN or ERROR lines, no orders; scanner, history sync and 00:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 02:23.

### 2026-12-23 01:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 28 h), no WARN or ERROR lines, no orders; scanner, history sync, learning hub run, trading statements mail and 01:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 02:23.

### 2026-12-23 02:2x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 29 h), no ERROR lines, no orders. Two WARNs, both recovered: one 1 s demo stream drop (01:57) and one demo portfolio "unexpected EOF" (02:08). Scanner, history sync, learning hub run and 02:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 20:23–02:25 (full text in `.watcher/summaries/20261223T022535Z.md`): quiet; no ERRORs or orders; nothing fixed or deployed by the watcher. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-23 03:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 30 h), no WARN or ERROR lines, no orders; scanner, history sync, learning hub run and 03:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 08:25.

### 2026-12-23 04:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 31 h), no WARN or ERROR lines, no orders; scanner, history sync, learning hub run and 04:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 08:25.

### 2026-12-23 05:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 32 h), no ERROR lines, no orders; one 1 s demo stream drop (04:32, recovered). Scanner, history sync, learning hub run and 05:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 08:25.

### 2026-12-23 06:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 33 h), no ERROR lines, no orders; one 1 s demo stream drop (06:17, recovered). History sync, learning hub run and 06:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 08:25.

### 2026-12-23 07:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 34 h), no ERROR lines, no orders; no WARNs besides the 06:17 demo stream drop (recovered, 1 s). History sync, learning hub run and 07:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 08:25.

### 2026-12-23 08:2x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 35 h), no ERROR lines, no orders; one 1 s demo stream drop (07:50, recovered). Scanner runs from 08:02, history sync, learning hub run and 08:00 app backup fine. Trading check exit 3: the T212 Test agent is running, LSE open until 16:30 UTC; nothing waiting to deploy, so no deploy needed.
- Summary 02:25–08:27 (full text in `.watcher/summaries/20261223T082730Z.md`): quiet; no ERRORs or orders; three recovered 1 s demo stream drops; nothing fixed or deployed by the watcher. Waiting for the owner: candidate 6, the T212 questions (candidate 8), the watcher tokens, free disk for the watcher container, the cause of the unexplained restarts.

### 2026-12-23 09:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 36 h), no WARN or ERROR lines, no orders; scanner, history sync, learning hub run and 09:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:27.

### 2026-12-23 10:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 37 h), no WARN or ERROR lines, no orders; scanner, history sync, learning hub run and 10:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:27.

### 2026-12-23 11:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 38 h), no ERROR lines, no orders; two recovered demo stream drops (10:30, 10:31, EOF, reconnected in 1–2 s). Scanner, history sync, learning hub run and 11:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:27.

### 2026-12-23 12:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 39 h), no ERROR lines, no orders; two recovered demo stream drops (11:58, 12:01, EOF, reconnected in 1–2 s). Scanner, history sync, learning hub run and 12:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:27.

### 2026-12-23 13:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 40 h), no WARN or ERROR lines, no orders; scanner, history sync, learning hub run and 13:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:27.

### 2026-12-23 14:2x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 41 h), no WARN or ERROR lines in the last 70 min, no orders; 14:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy.
- Summary 08:27–14:29 (full text in `.watcher/summaries/20261223T142930Z.md`): 0.33.0 healthy throughout, T212 agent in LSE, no orders or ERRORs, four recovered 1–2 s demo stream drops; nothing fixed or deployed, nothing waiting.

### 2026-12-23 15:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 42 h), no WARN or ERROR lines in the last 70 min, no orders; scanner, history sync, learning hub run and 15:00 app backup fine. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:29.

### 2026-12-23 16:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 43 h), no ERROR lines, no orders; one recovered demo stream drop (15:44, ping timeout, reconnected in 1 s). Scanner, history sync, learning hub run and 16:00 app backup fine. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:29.

### 2026-12-23 17:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 44 h), no ERROR lines, no orders; only two TLS handshake WARNs (16:40, candidate 2). Scanner, history sync, learning hub run and 17:00 app backup fine. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:29.

### 2026-12-23 18:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 45 h), no ERROR lines, no orders; one recovered demo stream drop (17:31, ping timeout, reconnected in 1 s). Scanner, history sync, learning hub run and 18:00 app backup fine. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:29.

### 2026-12-23 19:2x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 46 h), no WARN or ERROR lines in the last 70 min, no orders; scanner, history sync, learning hub run and 19:00 app backup fine. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:29.

### 2026-12-23 20:3x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 47 h), no ERROR lines, no orders; only six TLS handshake WARNs at 20:20 (candidate 2). Trading check exit 3 (eToro Test and T212 Test agents running, NYSE open until 21:00 UTC); nothing waiting to deploy.
- Summary 14:29–20:31 (full text in `.watcher/summaries/20261223T203140Z.md`): 0.33.0 healthy throughout, T212 agent in LSE then NYSE, no orders or ERRORs, two recovered 1 s demo stream drops; nothing fixed or deployed, nothing waiting.

### 2026-12-23 21:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 48 h), no ERROR lines, no orders; three TLS handshake WARNs (20:37, 21:07; candidate 2). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 02:31.

### 2026-12-23 22:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 49 h), no ERROR lines, no orders; 18 TLS handshake WARNs (21:37–22:27, a burst at 22:26; candidate 2). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 02:31.

### 2026-12-23 23:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; 30 WARNs in the window, all TLS handshake noise (candidate 2). Scanner, history sync, learning hub run, statements mail and 23:00 app backup fine. Trading check exit 3 (eToro Test agent running, ASX open until 03:10 UTC); nothing waiting to deploy. Next 6-hour summary due after 02:31.

### 2026-12-24 00:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; four WARNs in the window, all TLS handshake noise (23:37, 00:07; candidate 2). Trading check exit 3 (eToro Test agent running, ASX open until 03:10 UTC); nothing waiting to deploy. Next 6-hour summary due after 02:31.

### 2026-12-24 01:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; five WARNs in the window: four TLS handshake noise (00:37, 01:07, 01:19; candidate 2) and one recovered 1 s eToro stream drop (00:56, ping timeout). Trading check exit 3 (eToro Test agent running, ASX open until 03:10 UTC); nothing waiting to deploy. Next 6-hour summary due after 02:31.

### 2026-12-24 02:3x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; six WARNs: four TLS handshake noise (01:37, 02:07; candidate 2) and two demo portfolio "unexpected EOF" reads (02:07, 02:09; one dropped connection, recovered on the next poll). Trading check exit 3 (eToro Test agent running, ASX open until 03:10 UTC); nothing waiting to deploy. App backup 02:00 fine.
- Summary 20:31–02:33 (full text in `.watcher/summaries/20261224T023354Z.md`): 0.33.0 healthy, demo agent in ASX, no ERRORs or orders, only noise and short demo stream drops; nothing fixed or deployed. Next 6-hour summary due after 08:33.

### 2026-12-24 03:3x UTC — hourly pass
- 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders. One short network/DNS outage at 03:06:03–03:06:42 (Docker DNS 127.0.0.11 lookups timed out; eToro portfolio/trade-history reads, T212 account summary and the eToro stream failed, stream reconnected; supervisor passes logged errors and retried, reads only, recovered; fail-closed as designed). Plus two TLS handshake WARNs (02:37, 03:07; candidate 2). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. App backup 03:00 fine.

### 2026-12-24 04:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; only two TLS handshake WARNs at 03:37 and 04:07 (candidate 2). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. App backup 04:00 fine. Next 6-hour summary due after 08:33.

### 2026-12-24 05:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; four TLS handshake WARNs (04:37 ×2, 04:52, 05:07; candidate 2). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. App backup 05:00 fine.

### 2026-12-24 06:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; four TLS handshake WARNs (05:37 ×2, 06:07 ×2; candidate 2). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. App backup 06:00 fine. Next 6-hour summary due after 08:33.

### 2026-12-24 07:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; three TLS handshake WARNs (06:37, 07:07 x2; candidate 2). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. App backup 07:00 fine. Next 6-hour summary due after 08:33.

### 2026-12-24 08:3x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; two TLS handshake WARNs (07:37, 08:07; candidate 2). Scanner runs, history sync and 08:00 app backup fine; one expired session purged (08:22). Trading check exit 3 (eToro Test and T212 Test agents running, LSE open until 12:30 UTC); nothing waiting to deploy.
- Summary 02:33–08:36 (full text in `.watcher/summaries/20261224T083600Z.md`): 0.33.0 healthy, demo agent in ASX then demo/T212 agents in LSE, no ERRORs or orders, one 40 s DNS outage at 03:06 (reads only, recovered), TLS noise; nothing fixed or deployed. Next 6-hour summary due after 14:36.

### 2026-12-24 09:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; four TLS handshake WARNs (09:20 ×2, 09:21 ×2, 09:24 ×2; candidate 2). Scanner runs, history sync and 09:00 app backup fine. Trading check exit 3 (eToro Test and T212 Test agents running, LSE open until 12:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:36.

### 2026-12-24 10:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no WARN or ERROR lines, no orders. Scanner runs every 5 min, history sync and 10:00 app backup fine. Trading check exit 3 (eToro Test and T212 Test agents running, LSE open until 12:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:36.

### 2026-12-24 11:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no WARN or ERROR lines, no orders. Scanner runs every 5 min, history sync and 11:00 app backup fine. Trading check exit 3 (eToro Test and T212 Test agents running, LSE open until 12:30 UTC); nothing waiting to deploy. Next 6-hour summary due after 14:36.

### 2026-12-24 12:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no WARN or ERROR lines, no orders. Scanner runs every 5 min, history sync and 12:00 app backup fine. Trading check exit 0 (not trading, 3 accounts; LSE closed 12:30); nothing waiting to deploy. Next 6-hour summary due after 14:36.

### 2026-12-24 13:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no WARN or ERROR lines, no orders. History sync, learning after the close (13:07) and 13:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 14:36.

### 2026-12-24 14:3x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; one TLS handshake WARN (14:14; candidate 2) and two handled candle rate limits (14:31, 14:36; candidate 12). Scanner runs, history sync, learning hub and 14:00 app backup fine. Trading check exit 3 (eToro Test and T212 Test agents running, NYSE open until 18:00 UTC); nothing waiting to deploy.
- Summary 08:36–14:38 (full text in `.watcher/summaries/20261224T143829Z.md`): 0.33.0 healthy, demo/T212 agents in LSE then the NYSE open, no ERRORs or orders, TLS noise and handled candle rate limits; nothing fixed or deployed. Next 6-hour summary due after 20:38.

### 2026-12-24 15:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; handled candle rate limits (candidate 12) about every 5 min on demo (14:31–15:31). Scanner runs, history sync, learning hub and 15:00 app backup fine. Trading check exit 3 (eToro Test and T212 Test agents running, NYSE open until 18:00 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:38.

### 2026-12-24 16:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; handled candle rate limits (candidate 12) every 5 min on demo (15:31–16:36). Scanner runs, history sync, learning hub and 16:00 app backup fine. Trading check exit 3 (eToro Test and T212 Test agents running, NYSE open until 18:00 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:38.

### 2026-12-24 17:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; handled candle rate limits (candidate 12) every 5 min on demo (16:31–17:26). Scanner runs, history sync, learning hub and 17:00 app backup fine. Trading check exit 3 (eToro Test and T212 Test agents running, NYSE open until 18:00 UTC); nothing waiting to deploy. Next 6-hour summary due after 20:38.

### 2026-12-24 18:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no ERROR lines, no orders; one handled T212 rate limit (17:47, account summary, reset in 5 s). Scanner runs, history sync, learning hub, learning after the close (18:37) and 18:00 app backup fine. Trading check exit 0 (not trading, 3 accounts) after the NYSE close; nothing waiting to deploy. Next 6-hour summary due after 20:38.

### 2026-12-24 19:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 days), no WARN or ERROR lines, no orders. History sync, learning hub (19:02) and 19:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 20:38.

### 2026-12-24 20:4x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 3 days), no ERROR lines, no orders; two TLS handshake WARNs (19:56; candidate 2) and one recovered 1 s demo stream drop (19:59). History sync, learning hub (20:02) and 20:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 14:38–20:41 (full text in `.watcher/summaries/20261224T204103Z.md`): 0.33.0 healthy, demo/T212 agents in NYSE until 18:00, no ERRORs or orders, handled candle rate limits and TLS noise; nothing fixed or deployed. Next 6-hour summary due after 02:41.

### 2026-12-24 21:4x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 3 days), no ERROR lines, no orders; one TLS handshake WARN pair (20:44, a browser; candidate 2) and a 401 on /auth/me before the login page loaded. History sync, learning hub (21:02), T212 instrument list refresh and 21:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 02:41.

### 2026-12-24 22:4x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 3 days), no ERROR lines, no orders; a burst of TLS handshake WARNs at 22:39–22:40 (about 30, one browser at 192.168.65.1 not trusting the self-signed certificate; candidate 2). History sync, learning hub (22:02), 22:00 app backup and trading statement mail (2 sent) fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 02:41.

### 2026-12-24 23:4x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 3 days), no ERROR lines, no orders; no WARN lines in the 22:34–23:37 part of the window apart from the 22:39–22:40 TLS burst already noted (candidate 2). History sync, learning hub (23:02) and 23:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 02:41.

### 2026-12-25 00:4x UTC — hourly pass (blind)
- Blind pass: every Bash call failed with `EROFS: read-only file system, mkdir '/tmp/claude-0/...'` (the watcher container's disk is read-only again, as on 12-12, 12-15 and 12-20). `deploy.sh --status`, the trading check and `docker logs` could not run, so nothing was observed. Nothing fixed, committed or deployed; this note is left uncommitted because git needs Bash. Needs the owner: free or restart the watcher container's /tmp. Next 6-hour summary due after 02:41.

### 2026-12-25 UTC (later pass) — hourly pass (blind)
- Blind again: every Bash call fails with `EROFS: read-only file system, mkdir '/tmp/claude-0/...'`, so the status, trading check and `docker logs` could not run and nothing was observed. Nothing fixed, committed or deployed; this note and the 00:4x one stay uncommitted because git needs Bash. Waiting for the owner: free or restart the watcher container's /tmp. The 6-hour summary is overdue and will be written when Bash works.

### 2026-12-25 UTC (next pass) — hourly pass (blind)
- Blind again: Bash still fails with `EROFS` on `/tmp/claude-0/...`; status, trading check and logs not run, nothing observed, nothing committed or deployed. Waiting for the owner: free or restart the watcher container's /tmp.

### 2026-12-25 UTC (fourth blind pass) — hourly pass (blind)
- Blind again: all four Bash calls (status, trading check, logs) failed with the same `EROFS` on `/tmp/claude-0/...`. Nothing observed, fixed, committed or deployed. The notes file edits since 00:4x are still uncommitted (git needs Bash). The 6-hour summary is overdue (last row 2026-12-24 20:41) and will be written when Bash works. Waiting for the owner: free or restart the watcher container's /tmp.

### 2026-12-25 UTC (fifth blind pass) — hourly pass (blind)
- Blind again: Bash fails with `EROFS` on `/tmp/claude-0/...` (tried the status command twice more); status, trading check and logs not run, nothing observed, nothing committed or deployed. Notes edits since 00:4x remain uncommitted. 6-hour summary still overdue. Waiting for the owner: free or restart the watcher container's /tmp.

### 2026-12-25 08:2x UTC — hourly pass and 6-hour summary
- Bash works again. The whole stack restarted at 08:27 (app, MariaDB, Mailpit up 7 s at the check; cause unknown); app healthy, version 0.33.0 (build 605), demo stream connected, only the expected REAL_TRADING=on warning, no ERRORs, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Latest app backup 08:00 fine.
- Summary 20:41–08:28 (full text in `.watcher/summaries/20261225T082800Z.md`): quiet to 23:4x, passes 00:4x–07:4x blind (watcher /tmp read-only, the fourth time), stack restart 08:27; nothing fixed or deployed. Next 6-hour summary due after 14:28.

### 2026-12-25 09:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up about an hour since the 08:27 stack restart), demo and T212 agents running; no WARN after the start-up REAL_TRADING=on one, no ERRORs, no orders. History sync, learning hub (09:07) and 09:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 14:28.

### 2026-12-25 10:1x UTC — hourly pass
- Quiet: 0.33.0 healthy (up 2 h), no ERRORs, no orders; only TLS handshake noise (10:02, five lines, candidate 2). History sync, learning hub (10:07) and 10:00 app backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 14:28.

### 2026-12-25 11:0x UTC — hourly pass
- The whole stack restarted again at 11:06 (app, MariaDB, Mailpit up 13 s at the check; second unexplained restart today after 08:27, cause unknown, start clean). App 0.33.0 (build 605) healthy, 3 accounts reconciled, demo and T212 agents back to running, only the expected REAL_TRADING=on warning, no ERRORs, no orders. Before the restart: quiet, TLS noise (10:02), history sync, learning hub (10:07) and 10:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 14:28.

### 2026-12-25 12:0x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up about an hour since the 11:06 restart), demo and T212 agents running, no WARN after the start-up one, no ERRORs, no orders. History sync every 15 min and the 12:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 14:28.

### 2026-12-25 13:0x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 2 h), no WARN or ERROR lines, no orders. History sync, learning hub (12:11) and the 13:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 14:28.

### 2026-12-25 14:0x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 3 h), no WARN or ERROR lines, no orders. History sync, learning hub (13:11) and the 14:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 14:28.

### 2026-12-25 15:0x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 4 h), no ERRORs, no orders. Only WARNs: TLS handshake noise at 14:34 (candidate 2), followed by an admin sign-in and UI reads (200). History sync, learning hub (14:11), public sources and the 15:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 08:28–15:08 (full text in `.watcher/summaries/20261225T150809Z.md`): 0.33.0 healthy, second unexplained clean stack restart at 11:06, no ERRORs or orders; nothing fixed or deployed. Next 6-hour summary due after 21:08.

### 2026-12-25 16:0x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 5 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (15:11) and the 16:00 backup fine; a UI session read the watchlist pages (200). Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:08.

### 2026-12-25 17:0x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 6 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (16:11) and the 16:00 and 17:00 backups fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:08.

### 2026-12-25 18:0x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 7 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (17:11) and the 18:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:08.

### 2026-12-25 19:0x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 8 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (18:11), public sources (18:43) and the 18:00 and 19:00 backups fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:08.

### 2026-12-25 20:0x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 9 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (19:11) and the 19:00 and 20:00 backups fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:08.

### 2026-12-25 21:1x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 10 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (20:11) and the 20:00 and 21:00 backups fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 15:08–21:10 (full text in `.watcher/summaries/20261225T211033Z.md`): 0.33.0 healthy, not trading, no ERRORs or orders, one TLS warning at 14:34; nothing fixed or deployed. Next 6-hour summary due after 03:10.

### 2026-12-25 22:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 11 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (21:11) and the 22:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 03:10.

### 2026-12-25 23:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 12 h), no ERROR lines, no orders. Two TLS handshake warnings at 22:25 (candidate 2, noise). History sync every 15 min, learning hub (22:11), trading statements mailed (22:33), T212 instrument list refreshed (23:07) and the 23:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 03:10.

### 2026-12-26 00:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 13 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (23:11) and the 00:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 03:10.

### 2026-12-26 01:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 14 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (00:11, 01:11) and the 01:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 03:10.

### 2026-12-26 02:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 15 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (02:11) and the 02:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 03:10.

### 2026-12-26 03:1x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 16 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (03:11) and the 03:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 21:10–03:12 (full text in `.watcher/summaries/20261226T031219Z.md`): 0.33.0 healthy, not trading, no ERRORs or orders, two TLS warnings at 22:25; nothing fixed or deployed. Next 6-hour summary due after 09:12.

### 2026-12-26 04:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 17 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (04:11) and the 04:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 09:12.

### 2026-12-26 05:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 18 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (05:11) and the 05:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 09:12.

### 2026-12-26 06:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 19 h), no ERROR lines, no orders. Two handled WARNs at 06:11 and 06:12 (supervisor pass: Trading 212 account_summary HTTP 500, one-off upstream error, reads only). History sync every 15 min, learning hub (06:11), the 06:00 backup and trading statements mailed (06:03) fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 09:12.

### 2026-12-26 07:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 20 h), no ERROR lines, no orders. The two T212 account_summary HTTP 500 WARNs (06:11, 06:12) are the only WARNs in the 70 min window (one-off, reads only). History sync every 15 min, learning hub (07:11) and the 07:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 09:12.

### 2026-12-26 08:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 21 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (08:11) and the 08:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 09:12.

### 2026-12-26 09:1x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up 22 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (09:11) and the 09:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 03:12–09:14 (full text in `.watcher/summaries/20261226T091400Z.md`): 0.33.0 healthy, not trading, no ERRORs or orders, two handled T212 account_summary HTTP 500 WARNs (06:11, 06:12); nothing fixed or deployed. Next 6-hour summary due after 15:14.

### 2026-12-26 10:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 23 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (10:11) and the 10:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 15:14.

### 2026-12-26 11:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 24 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (11:11), T212 instrument list refresh (11:07) and the 11:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 15:14.

### 2026-12-26 12:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 25 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (12:11) and the 12:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 15:14.

### 2026-12-26 13:1x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up 26 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (13:11) and the 13:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 15:14.

### 2026-12-26 14:3x UTC — hourly pass
- Stack restarted at 14:30 (third unexplained clean restart in two days: app, MariaDB and Mailpit all up ~10 s at the check; cause unknown, like 12-25 08:27 and 11:06). 0.33.0 (build 605) came back healthy, eToro demo stream connected, only the expected REAL_TRADING=on warning. No ERROR lines, no orders. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 15:14.

### 2026-12-26 15:3x UTC — hourly pass and 6-hour summary
- Quiet since the 14:30 restart: 0.33.0 (build 605) healthy (up ~1 h), demo and T212 agents running after restart, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (15:15), T212 list refresh and the 15:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 09:14–15:31 (full text in `.watcher/summaries/20261226T153107Z.md`): 0.33.0 healthy, not trading, no ERRORs or orders, one unexplained clean stack restart at 14:30; nothing fixed or deployed. Next 6-hour summary due after 21:31.

### 2026-12-26 16:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~2 h since the 14:30 restart), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (16:15) and the 16:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:31.

### 2026-12-26 17:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~3 h), no ERROR lines, no orders. One WARN pair: browser TLS handshake errors (candidate 2, 17:30). History sync every 15 min, learning hub (17:15) and the 17:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:31.

### 2026-12-26 18:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~4 h), no ERROR lines, no orders. One WARN pair: browser TLS handshake errors (candidate 2, 17:30). History sync every 15 min, learning hub (18:15) and the 18:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:31.

### 2026-12-26 19:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~5 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (19:15), public sources read (19:07) and the 19:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:31.

### 2026-12-26 20:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~6 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (20:15) and the 20:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:31.

### 2026-12-26 21:3x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up ~7 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (21:15) and the 21:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 15:31–21:33 (full text in `.watcher/summaries/20261226T213305Z.md`): 0.33.0 healthy, not trading, no ERRORs or orders, one TLS WARN pair (17:30); no stack restart in this window; nothing fixed or deployed. Next 6-hour summary due after 03:33.

### 2026-12-26 22:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~8 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (22:15) and the 22:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 03:33.

### 2026-12-26 23:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~9 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (23:15) and the 23:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 03:33.

### 2026-12-27 00:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~10 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (00:15) and the 00:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 03:33.

### 2026-12-27 01:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~11 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (01:15) and the 01:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 03:33.

### 2026-12-27 02:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~12 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (02:15), T212 instrument list refresh (02:31) and the 02:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 03:33.

### 2026-12-27 03:3x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up ~13 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (03:15) and the 03:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 21:33–03:34 (full text in `.watcher/summaries/20261227T033400Z.md`): healthy, not trading, no WARN/ERROR lines or orders; nothing fixed or deployed; nothing waiting for the owner.

### 2026-12-27 04:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~14 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (04:15) and the 04:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 09:34.

### 2026-12-27 05:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~15 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (05:15) and the 05:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 09:34.

### 2026-12-27 06:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~16 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (06:15) and the 06:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 09:34.

### 2026-12-27 07:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~17 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (07:15), public sources read (07:07) and the 07:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 09:34.

### 2026-12-27 08:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~18 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (08:15) and the 08:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 09:34.

### 2026-12-27 09:3x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up ~19 h), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (09:15) and the 09:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 03:34–09:37 (full text in `.watcher/summaries/20261227T093700Z.md`): healthy, Sunday, not trading, no WARN/ERROR lines or orders; nothing fixed or deployed; nothing waiting for the owner.

### 2026-12-27 10:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~20 h), Sunday, not trading, no ERRORs or orders. One burst of five TLS handshake WARNs (10:03, candidate 2), history sync every 15 min, learning hub (10:15) and the 10:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 15:37.

### 2026-12-27 11:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~21 h), Sunday, not trading, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (11:15), public sources read (11:07) and the 11:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 15:37.

### 2026-12-27 12:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~22 h), Sunday, not trading, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (12:15) and the 12:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 15:37.

### 2026-12-27 13:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~23 h), Sunday, not trading, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (13:15) and the 13:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 15:37.

### 2026-12-27 14:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~24 h), Sunday, not trading, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (14:15), T212 instrument list refreshed (14:31) and the 14:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 15:37.

### 2026-12-27 15:3x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 (build 605) healthy (up ~25 h), Sunday, not trading, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (15:15) and the 15:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- Summary 09:37–15:38 (full text in `.watcher/summaries/20261227T153800Z.md`): healthy, Sunday, not trading, no ERRORs or orders, one TLS WARN burst (10:03); nothing fixed or deployed; nothing waiting for the owner.

### 2026-12-27 16:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~26 h), Sunday, not trading, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (16:15) and the 16:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:38.

### 2026-12-27 17:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~27 h), Sunday, not trading, no ERRORs or orders. Two TLS handshake WARNs (16:46, candidate 2) and one recovered 1 s demo stream drop (17:24). History sync every 15 min, learning hub (17:15) and the 17:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:38.

### 2026-12-27 18:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~28 h), Sunday, not trading, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (18:15) and the 18:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:38.

### 2026-12-27 19:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~29 h), Sunday, not trading, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (19:15), public sources read (19:07) and the 19:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:38.

### 2026-12-27 20:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~30 h), Sunday, not trading, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (20:15) and the 20:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy. Next 6-hour summary due after 21:38.

### 2026-12-27 21:3x UTC — hourly pass
- Quiet: 0.33.0 (build 605) healthy (up ~32 h), Sunday, not trading, no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (21:15), mail purge and the 21:00 backup fine. Trading check exit 0 (not trading, 3 accounts); nothing waiting to deploy.
- 6-hour summary written to `.watcher/summaries/20261227T214000Z.md`: 15:38–21:40, 0.33.0 healthy, not trading, no orders or ERRORs, nothing fixed or deployed, nothing waiting.

### 2026-12-27 22:3x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~32 h), Sunday, not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (22:15), mail purge and the 22:00 backup fine. Nothing waiting to deploy.

### 2026-12-27 23:3x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~33 h), Sunday, not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (23:15), public sources (23:07) and the 23:00 backup fine. Nothing waiting to deploy. Next 6-hour summary due after 03:40.

### 2026-12-28 00:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~34 h), Sunday, not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (00:15) and the 00:00 app backup fine. Nothing waiting to deploy. Next 6-hour summary due after 03:40.

### 2026-12-28 01:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~35 h), Monday early (UTC), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (01:15) and the 01:00 app backup fine. Nothing waiting to deploy. Next 6-hour summary due after 03:40.

### 2026-12-28 02:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~36 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (02:15), Trading 212 instrument list refresh (02:31) and the 02:00 app backup fine. Nothing waiting to deploy. Next 6-hour summary due after 03:40.

### 2026-12-28 03:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~37 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, public sources (03:07), learning hub (03:15) and the 03:00 app backup fine. Nothing waiting to deploy. 6-hour summary written (`.watcher/summaries/20261228T034100Z.md`); next due after 09:40.

### 2026-12-28 04:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~38 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (04:15), mail sent (04:23) and the 04:00 app backup fine. Nothing waiting to deploy. Next 6-hour summary due after 09:40.

### 2026-12-28 05:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~39 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (05:15) and the 05:00 app backup fine. Nothing waiting to deploy. Next 6-hour summary due after 09:40.

### 2026-12-28 06:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~40 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (06:15), 06:00 app backup and mail purge fine. Nothing waiting to deploy. Next 6-hour summary due after 09:40.

### 2026-12-28 07:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~41 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (07:15), 07:00 app backup and public-sources read fine. Nothing waiting to deploy. Next 6-hour summary due after 09:40.

### 2026-12-28 08:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~42 h), not trading (check exit 0, 3 accounts), no orders. Only WARN: two TLS handshake errors at 07:50 from the Docker gateway (browser distrusting the self-signed certificate, harmless). History sync every 15 min, learning hub (08:15), 08:00 app backup and mail purge fine. Nothing waiting to deploy. Next 6-hour summary due after 09:40.

### 2026-12-28 09:4x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 healthy (up ~43 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (09:15) and the 09:00 app backup fine. Nothing waiting to deploy.
- 6-hour summary written to `.watcher/summaries/20261228T094400Z.md`: 03:41–09:44, 0.33.0 healthy, not trading, no orders or ERRORs, one harmless TLS WARN pair (07:50), nothing fixed or deployed, nothing waiting.

### 2026-12-28 10:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~44 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (10:15) and the 10:00 app backup fine. Nothing waiting to deploy. Next 6-hour summary due after 15:44.

### 2026-12-28 11:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~45 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (11:15) and the 11:00 app backup fine. Nothing waiting to deploy. Next 6-hour summary due after 15:44.

### 2026-12-28 12:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~46 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (12:15) and the 12:00 app backup fine. Nothing waiting to deploy. Next 6-hour summary due after 15:44.

### 2026-12-28 13:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~47 h), not trading (check exit 0, 3 accounts), no WARN or ERROR lines, no orders. History sync every 15 min, learning hub (13:15) and the 13:00 app backup fine. Research run `failed:true` at 13:30 on live and demo (same as earlier passes; watch). Nothing waiting to deploy. Next 6-hour summary due after 15:44.

### 2026-12-28 14:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~48 h), no orders, no ERRORs. Trading check exit 3: the T212 Test agent is running with NYSE open until 21:00 UTC, so a deploy would be refused (nothing is waiting anyway). Only WARNs: demo candle rate limits (candidate 12) at 14:30, 14:35 and 14:40 (retry 16–18 s), handled; scanner runs completed on live and demo. History sync every 15 min, learning hub (14:15), 14:00 app backup and mail purge fine. Next 6-hour summary due after 15:44.

### 2026-12-28 15:4x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 healthy (up ~48 h), no orders, no ERRORs. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Only WARNs: handled demo candle rate limits (candidate 12) every 5 min, retry 16–19 s. Sync, learning hub (15:15) and 15:00 app backup fine.
- 6-hour summary written to `.watcher/summaries/20261228T154500Z.md`: 09:44–15:45, healthy, no orders or ERRORs, nothing fixed or deployed, nothing waiting.

### 2026-12-28 16:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~49 h), no orders, no ERRORs. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Only WARNs: handled demo candle rate limits (candidate 12) every 5 min, retry 19–21 s. Sync, learning hub (16:15) and 16:00 app backup fine. Next 6-hour summary due after 21:45.

### 2026-12-28 17:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~50 h), no orders, no ERRORs. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Only WARNs: handled demo candle rate limits (candidate 12) every 5 min, retry 19–27 s. Sync, learning hub (17:15) and 17:00 app backup fine. Next 6-hour summary due after 21:45.

### 2026-12-28 18:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~51 h), no orders, no ERRORs. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Only WARNs: handled demo candle rate limits (candidate 12) every 5 min, retry 16-23 s. Sync, learning hub (18:15), 18:00 app backup and 18:40 summary mail fine. Next 6-hour summary due after 21:45.

### 2026-12-28 19:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~52 h), no orders, no ERRORs. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Only WARNs: handled demo candle rate limits (candidate 12) every 5 min, retry 16-17 s. Sync, learning hub (19:15) and 19:00 app backup fine. Next 6-hour summary due after 21:45.

### 2026-12-28 20:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~53 h), no orders, no ERRORs. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Only WARNs: handled demo candle rate limits (candidate 12) every 5 min until 20:25, retry 15-25 s (none 20:30-20:45), plus one eToro stream ping timeout at 19:52 that reconnected within 1 s. Sync, learning hub (20:15) and 20:00 app backup fine. Next 6-hour summary due after 21:45.

### 2026-12-28 21:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~54 h), no WARN/ERROR lines, no orders. Trading check exit 0 (nothing trading after the 21:00 close); nothing waiting to deploy. Scanner, sync, learning hub (21:15), 21:00 app backup and after-close learning (21:35) fine. Summary written to `.watcher/summaries/20261228T214900Z.md`; next due after 03:50.

### 2026-12-28 22:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 0; nothing waiting to deploy. Sync, learning hub (22:15), 22:00 app backup and 22:32 statements mail (2) fine. Next 6-hour summary due after 03:50.

### 2026-12-28 23:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 0; nothing waiting to deploy. Scanner (demo removed 6 at 23:00), sync, learning hub (23:15), purge of old mail and 23:00 app backup fine. Next 6-hour summary due after 03:50.

### 2026-12-29 00:4x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 0; nothing waiting to deploy. Scanner, sync, learning hub (00:15), 00:00 app backup and 00:40 e-mail summary (1 sent) fine. Next 6-hour summary due after 03:50.

### 2026-12-29 01:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 0; nothing waiting to deploy. Scanner, sync, learning hub (01:15) and 01:00 app backup fine. Next 6-hour summary due after 03:50.

### 2026-12-29 02:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 0; nothing waiting to deploy. Scanner, sync, learning hub (02:15), 02:00 app backup and T212 instrument refresh (18726) fine. Next 6-hour summary due after 03:50.

### 2026-12-29 03:5x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 0; nothing waiting to deploy. Scanner, sync, learning hub (03:15) and 03:00 app backup fine. Summary written to `.watcher/summaries/20261229T035000Z.md`: 21:49–03:50, healthy, not trading, nothing fixed, deployed or waiting; next due after 09:50.

### 2026-12-29 04:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 0; nothing waiting to deploy. Scanner, sync, learning hub (04:15) and 04:00 app backup fine. Next 6-hour summary due after 09:50.

### 2026-12-29 05:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 0; nothing waiting to deploy. Scanner, sync, learning hub (05:15), 05:00 app backup and post-close learning (05:35) fine. Next 6-hour summary due after 09:50.

### 2026-12-29 06:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 0; nothing waiting to deploy. Sync, learning hub (06:15) and 06:00 app backup fine. Next 6-hour summary due after 09:50.

### 2026-12-29 07:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 0; nothing waiting to deploy. Sync, learning hub (07:15) and 07:00 app backup fine. Next 6-hour summary due after 09:50.

### 2026-12-29 08:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner, sync, learning hub (08:15) and 08:00 app backup fine. Next 6-hour summary due after 09:50.

### 2026-12-29 09:5x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 3 (T212 Test agent running); nothing waiting to deploy. Scanner, sync, learning hub (09:15) and 09:00 app backup fine. Summary written to `.watcher/summaries/20261229T095000Z.md`: 03:50–09:51, healthy, nothing fixed, deployed or waiting; next due after 15:50.

### 2026-12-29 10:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner, sync, learning hub (10:15) and 10:00 app backup fine. Next 6-hour summary due after 15:50.

### 2026-12-29 11:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner, sync, learning hub (11:15) and 11:00 app backup fine. Next 6-hour summary due after 15:50.

### 2026-12-29 12:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner, sync, learning hub (12:15) and 12:00 app backup fine. Next 6-hour summary due after 15:50.

### 2026-12-29 13:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~2 d), no WARN/ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Scanner, sync, learning hub (13:15) and 13:00 app backup fine; the 13:30 research run reported `failed:true` on both accounts (INFO, no WARN/ERROR; seen before, nothing opened). Next 6-hour summary due after 15:50.

### 2026-12-29 14:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~3 d), no ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. From the 14:30 US open the demo scanner hit the eToro candle rate limit (candidate 12) every 5 min (19–20 s Retry-After), handled each time. Trade sync, learning hub (14:15) and 14:00 app backup fine. Next 6-hour summary due after 15:50.

### 2026-12-29 15:5x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 healthy (up ~3 d), no ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, LSE open until 16:30 UTC); nothing waiting to deploy. Demo scanner candle rate-limit WARNs (19–26 s Retry-After) continued every 5 min, each handled. Sync, learning hub (15:15) and 15:00 app backup fine. Summary written to `.watcher/summaries/20261229T155356Z.md`: 09:51–15:54, healthy, nothing fixed, deployed or waiting; next due after 21:50.

### 2026-12-29 16:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~3 d), no ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Demo scanner candle rate-limit WARNs (12–23 s Retry-After) every 5 min, each handled; one eToro stream disconnect at 16:14 reconnected within 1 s. Sync, learning hub (16:15) and 16:00 app backup fine. Next 6-hour summary due after 21:50.

### 2026-12-29 17:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~3 d), no ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Demo scanner candle rate-limit WARNs (15–16 s Retry-After) every 5 min, each handled; one eToro stream ping timeout at 16:57 reconnected within 2 s. Sync, learning hub (17:15) and 17:01 app backup fine. Next 6-hour summary due after 21:50.

### 2026-12-29 18:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~3 d), no ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Demo scanner candle rate-limit WARNs (16–17 s Retry-After) every 5 min, each handled. Sync, learning hub (18:15) and 18:00 app backup fine. Next 6-hour summary due after 21:50.

### 2026-12-29 19:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~3 d), no ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Demo scanner candle rate-limit WARNs (16–18 s Retry-After) every 5 min, each handled. Sync, learning hub (19:15) and 19:00 app backup fine. Next 6-hour summary due after 21:50.

### 2026-12-29 20:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~3 d), no ERROR lines, no orders. Trading check exit 3 (T212 Test agent running, NYSE open until 21:00 UTC); nothing waiting to deploy. Demo scanner candle rate-limit WARNs (17–22 s Retry-After) every 5 min until 20:25, none after; each handled. Sync, learning hub (20:15) and 20:00 app backup fine. Next 6-hour summary due after 21:50.

### 2026-12-29 21:5x UTC — hourly pass and 6-hour summary
- Quiet: 0.33.0 healthy (up ~3 d), no ERROR lines, no orders. Trading check exit 0 (nothing trading after the NYSE close); nothing waiting to deploy. One eToro stream ping timeout at 21:16 reconnected within 2 s. No candle rate-limit WARNs this hour. Sync, learning hub (21:15), after-close learning (21:35) and 21:00 app backup fine. Summary written to `.watcher/summaries/20261229T215556Z.md`: 15:54–21:55, healthy, nothing fixed, deployed or waiting; next due after 03:55.

### 2026-12-29 22:5x UTC — hourly pass
- Quiet: 0.33.0 healthy (up ~3 d), no WARN or ERROR lines, no orders. Trading check exit 0 (nothing trading); nothing waiting to deploy. Sync (every 15 min), learning hub (22:15), 22:00 app backup, trading statements mailed (22:32) fine. Next 6-hour summary due after 03:55.
