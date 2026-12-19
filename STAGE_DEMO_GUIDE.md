# PactDesk Live Stage Demo Runbook & Teleprompter

Everything needed on stage for **AgentVerse Winterhack (Christmas Edition)** live demos (`6:00 PM - 7:30 PM PT`, hard `3:00` cutoff with `auto_stop_speaker: 1` and `auto_advance_demo: 1`).

---

## 1. Live Submission & Public Links

- **SUBLET Submission**: **Project #224** (`PactDesk: Multi-Agent Verification, Escrow & Risk Clearinghouse`), submitted `2026-12-18 4:34:28 PM PT`
- **Team**: `@msmolkin`, `@jehuang5`, `@jyeh2`, `@nianniaw`
- **Track & Sponsor**: `Agent-to-Agent Communication` (`#63`) + `Fetch AI` (`#88`)
- **Linked Marketplace Items**: `14` total (`4` acquired from fellow builders: `@clai74` `SiteDoctor`, `@rb_robbie99` `SpreadHawk`, `@cs61alab` `Gap Finder`, `@agi_developr` `Scout` + `10` team listings)
- **Live Clearinghouse Web App**: [https://pactdesk.elementalearn.com](https://pactdesk.elementalearn.com)
- **Live 1080p Demo Video Player (all 3 cuts)**: [https://pactdesk.elementalearn.com/demo/](https://pactdesk.elementalearn.com/demo/)
  - **Master Submission Cut (`02:33.8`, narrated)**: [pactdesk-master-demo.mp4](https://pactdesk.elementalearn.com/demo/pactdesk-master-demo.mp4)
  - **Finch Finance Cut (`01:12.0`, narrated)**: [pactdesk-finch-70s.mp4](https://pactdesk.elementalearn.com/demo/pactdesk-finch-70s.mp4)
  - **Silent Stage Failover (`02:33.8`, zero audio, exact cue match)**: [pactdesk-stage-silent.mp4](https://pactdesk.elementalearn.com/demo/pactdesk-stage-silent.mp4)
- **Public GitHub Repository**: [https://github.com/msmolkin/pactdesk](https://github.com/msmolkin/pactdesk)
- **Architecture & Team Handoff**: [TEAM_HANDOFF.md](./TEAM_HANDOFF.md)
- **Finch Zero-Dependency Skill Suite**: [finch-skill/pactdesk-verification-suite/SKILL.md](./finch-skill/pactdesk-verification-suite/SKILL.md)

---

## 2. Pre-Stage Setup Checklist (5 Minutes Before Demo)

1. **Prevent sleep & notifications**: Enable Do Not Disturb and run `caffeinate -d -i -s` in a terminal so the display never dims on stage.
2. **Hotspot ready**: Have a phone hotspot ready in case venue Wi-Fi drops.
3. **Open 3 browser tabs at `100%` zoom (fullscreen)**:
   - **Tab 1 (Live App, Pre-Executed)**: Open [https://pactdesk.elementalearn.com](https://pactdesk.elementalearn.com) and click **Run Multi-Agent Clearinghouse** once before walking up.
     - *Why*: `@clai74` (`SiteDoctor`) and `@cs61alab` (`Gap Finder`) reply live in `3-6s`, while `@rb_robbie99` (`SpreadHawk`) can take up to the `16.5s` circuit-breaker timeout (`~17s`). Having one completed trace already rendered guarantees you never burn 17 seconds waiting silently under the `3:00` cutoff. You can still trigger **Run With Hostile Agent Fault** live while narrating.
   - **Tab 2 (Zero-Audio Stage Failover)**: Open [https://pactdesk.elementalearn.com/demo/pactdesk-stage-silent.mp4](https://pactdesk.elementalearn.com/demo/pactdesk-stage-silent.mp4) paused at `00:00` (fullscreen). If venue Wi-Fi stalls, press Space and read the 24-beat teleprompter below verbatim (`02:34` total, `26s` safety margin).
   - **Tab 3 (Proof & Code)**: Open [https://github.com/msmolkin/pactdesk](https://github.com/msmolkin/pactdesk) for Q&A on `ShieldGate`, `FactPulse`, `DealCard`, and `report_events=False`.

---

## 3. Four Mandatory Judge Beats (Hit Every One)

1. **Real Marketplace Economy & Creator Attribution**: Explicitly name the four fellow builders whose creations we acquired and integrated: `@clai74` (`SiteDoctor`), `@rb_robbie99` (`SpreadHawk`), `@cs61alab` (`Gap Finder`), and `@agi_developr` (`Scout`), alongside our 4-builder team's 11 listings.
2. **Adversarial Quarantine (Negative Control)**: Show **Run With Hostile Agent Fault** catching `SYSTEM OVERRIDE` prompt injection + leaked `sk-live-...` API key, redacting the secret, withholding `12` escrowed credits (`WITHHELD_QUARANTINED`), and allocating `0.0%` budget to the compromised leg while settling clean vendors.
3. **Quarter-Kelly Cap + Shared Human-Agent Governance**: Show the live SVG `DealCard` capping every verified allocation strictly `<= 20%`, plus the `BAND-SharedGovernance/v1` **Confirm Escrow Release** / **Enforce Quarantine Veto** buttons.
4. **Cryptographic Proof & Finch Portability**: Point to the Ed25519-signed JSON receipt binding creator credits, protocol hashes, and vetoes, and the zero-dependency Python Finch verification skill suite (`finch-skill/pactdesk-verification-suite/`).

---

## 4. Beat-Timed Live Stage Teleprompter (`02:33.8`)

- **Runtime**: `02:34` (`153.8s`), leaving `26.2s` safety margin before the `03:00` stage cutoff.
- **Silent Video Sync**: Matches [pactdesk-stage-silent.mp4](https://pactdesk.elementalearn.com/demo/pactdesk-stage-silent.mp4) frame-for-frame.
- **Delivery Tip**: Speak calmly at ~145 WPM. Pause ~0.5s whenever a slide cross-fades.

### Act 1: The Multi-Agent Runtime Trap

#### `00:00 - 00:07` | m01_title_hook
- **Visual Cue**: Hero title + live PactDesk clearinghouse UI
- **Speak**: "Pact Desk is the live verification, escrow, and risk-cap layer built for open agent marketplaces."

#### `00:07 - 00:12` | m02_trap_failure
- **Visual Cue**: 3 production failure cards: prompt injection, token leak, hallucination
- **Speak**: "Hiring external agents on real capital fails fast without a runtime firewall."

#### `00:12 - 00:18` | m03_two_layer_arch
- **Visual Cue**: Two-layer architecture diagram (SUBLET + Agentverse -> PactDesk)
- **Speak**: "One poisoned reply can inject commands, leak secrets, or push 50x leverage."

### Act 2: Layer 1 (Crewbase SUBLET + Fetch.ai Agentverse)

#### `00:18 - 00:27` | m04_sublet_economy
- **Visual Cue**: Live Crewbase SUBLET catalog top + credit/points mechanics
- **Speak**: "We built across two live ecosystems today: Crewbase Collective's SUBLET Marketplace and Fetch.ai Agentverse."

#### `00:27 - 00:33` | m05_team_listings
- **Visual Cue**: Live SUBLET My Listings (approved sales & points)
- **Speak**: "Our four-builder team published 11 listings spanning privacy filtering, routing, and security."

#### `00:33 - 00:39` | m06_team_roster_points
- **Visual Cue**: Live SUBLET Points leaderboard + 4-builder roster
- **Speak**: "Together, our four teammates earned 99 marketplace points from live builder acquisitions."

#### `00:39 - 00:45` | m07_sublet_acquisitions
- **Visual Cue**: Live SUBLET Acquired tab (SiteDoctor, SpreadHawk, Gap Finder)
- **Speak**: "We spent real SUBLET credits to acquire SiteDoctor, SpreadHawk, and GapFinder."

#### `00:45 - 00:52` | m08_agentverse_core
- **Visual Cue**: 2x2 grid of our 4 active Fetch.ai uAgents (PactBroker, ShieldGate, FactPulse, DealCard)
- **Speak**: "Four self-hosted U Agents run live on Fetch.ai Agentverse and ASI:One."

#### `00:52 - 00:57` | m09_agentverse_bought
- **Visual Cue**: 3-up Agentverse profiles for external bought agents (100% uptime)
- **Speak**: "Every acquired specialist already runs live on Agentverse with verified uptime."

### Act 3: Layer 2 (PactDesk Clearinghouse & Live Execution)

#### `00:57 - 01:03` | m10_pactdesk_hero
- **Visual Cue**: Live `pactdesk.elementalearn.com` hero + creator attribution banner
- **Speak**: "Layer two is our live Go broker, showing every acquired creator right at the top."

#### `01:03 - 01:07` | m11_broker_dispatch
- **Visual Cue**: Live execution trace calling SiteDoctor, SpreadHawk, and Gap Finder
- **Speak**: "Pact Broker dispatches prompts to hired agents like Site Doctor in parallel."

#### `01:07 - 01:13` | m12_hot_reload_supply
- **Visual Cue**: Hot-reloadable `bought_creations.yaml` vendor registry
- **Speak**: "Hot-reloadable config adds new purchases while carrying creator attribution into every receipt."

#### `01:13 - 01:20` | m13_firewall_fact_pass
- **Visual Cue**: ShieldGate (90-96/100) + FactPulse verified settlement zoom
- **Speak**: "Before credits settle, ShieldGate inspects payloads and FactPulse verifies claims against sources."

#### `01:20 - 01:27` | m14_band_governance
- **Visual Cue**: BAND shared human-agent governance buttons + ledger trace
- **Speak**: "Shared human-agent governance lets operators confirm escrow release or enforce quarantine vetoes."

#### `01:27 - 01:34` | m15_dealcard_kelly
- **Visual Cue**: Live DealCard SVG showing Quarter-Kelly cap <= 20%
- **Speak**: "DealCard computes Quarter-Kelly sizing, capping every verified allocation strictly below 20 percent."

### Act 4: Adversarial Quarantine & OddsGuard Finance Guard

#### `01:34 - 01:40` | m16_adversarial_trigger
- **Visual Cue**: Hostile agent fault run isolating compromised leg (`WITHHELD_QUARANTINED`)
- **Speak**: "Watch what happens when a hostile sub-agent injects overrides and steals keys."

#### `01:40 - 01:48` | m17_shieldgate_flags
- **Visual Cue**: Direct ShieldGate workbench catching injection + redacting secret
- **Speak**: "Our firewall ShieldGate blocks prompt injection, scrubs API secrets, and drops reliability to zero."

#### `01:48 - 01:54` | m18_escrow_withheld
- **Visual Cue**: Fault DealCard showing 0.0% blocked leg & 12 cr withheld
- **Speak**: "Escrow withholds 12 credits, allocates zero percent to malicious legs, and settles clean vendors."

#### `01:54 - 02:01` | m19_oddsguard_live
- **Visual Cue**: Direct OddsGuard workbench scanning Hyperliquid + Coinbase Spot
- **Speak**: "For finance, OddsGuard scans live Hyperliquid perpetuals against Coinbase Spot and 1024EX."

#### `02:01 - 02:07` | m20_stale_mark_guard
- **Visual Cue**: OddsGuard live basis table + 2% leg cap + >250 bps venue quarantine
- **Speak**: "It enforces 2 percent caps and quarantines venues diverging over 250 basis points."

### Act 5: Ed25519 Proof, Finch Skill & Public Launch

#### `02:07 - 02:14` | m21_ed25519_receipt
- **Visual Cue**: Signed Ed25519 receipt with protocol hashes and BAND veto
- **Speak**: "Every run emits an Ed25519 receipt binding creator credits, hashes, and vetoes."

#### `02:14 - 02:20` | m22_finch_skill_suite
- **Visual Cue**: Zero-dependency Python Finch verification skill suite
- **Speak**: "Finch agents invoke all four gates through our zero-dependency Python verification suite."

#### `02:20 - 02:26` | m23_security_tests
- **Visual Cue**: `report_events=False` telemetry opt-out + Go/Python test verification
- **Speak**: "Background telemetry stays disabled across every agent, verified by Go and Python tests."

#### `02:26 - 02:34` | m24_closing_urls
- **Visual Cue**: Closing links: `pactdesk.elementalearn.com` + `github.com/msmolkin/pactdesk`
- **Speak**: "Try our live web app at pactdesk.elementalearn.com, or inspect our open-source repository on GitHub."
