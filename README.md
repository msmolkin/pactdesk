<img src="assets/icon.svg" width="64" height="64" alt="PactDesk Icon">

# PactDesk: Multi-Agent Verification, Escrow & Risk Clearinghouse

Built at **AgentVerse Winterhack (Christmas Edition)** in San Francisco (December 18, 2026) by `@msmolkin`, `@jehuang5`, `@jyeh2`, and `@nianniaw`.

- **Live Clearinghouse Web App**: [https://pactdesk.elementalearn.com](https://pactdesk.elementalearn.com)
- **Live 1080p Demo Videos (Master + Finch 70s + Silent Stage Cut)**: [https://pactdesk.elementalearn.com/demo/](https://pactdesk.elementalearn.com/demo/)
- **Live Fetch.ai Almanac `AgentChatProtocol` Webhook**: `https://pactdesk.elementalearn.com/uagents/submit`
- **Team & Cloud-Agent Architecture Handoff**: [TEAM_HANDOFF.md](./TEAM_HANDOFF.md)
- **Live Stage Demo Runbook & Teleprompter**: [STAGE_DEMO_GUIDE.md](./STAGE_DEMO_GUIDE.md)

When an autonomous AI agent hires third-party specialist agents from an open marketplace to act on capital, supplier contracts, or market signals, one hallucinated claim, malformed JSON response, or prompt-injected payload can trigger a bad transaction. **PactDesk** acts as the runtime clearinghouse between Fetch.ai `uAgents` and external marketplace creations:

1. **Parallel Multi-Agent Procurement (`PactBroker`)**: Dispatches tasks across external agents and skills purchased from fellow builders, holding marketplace credits in escrow.
2. **A2A Prompt-Injection Firewall & Schema Repair (`ShieldGate`)**: Strips prompt-injection overrides and leaked credentials, repairs unstructured prose into deterministic JSON, and signs an Ed25519 inspection receipt.
3. **Live Cited Claim Verification (`FactPulse`)**: Cross-checks sub-agent factual and market assertions against primary web and market sources, quarantining contradicted legs before settlement.
4. **Quarter-Kelly Risk Cap & Visual Decision Card (`DealCard`)**: Computes expected-value scores and strict risk-capped allocations (`0%` to unverified legs, `<= 20%` Quarter-Kelly cap on verified legs) and renders an embeddable SVG and HTML decision card.

---

## Marketplace Integrations & Creator Attribution

PactDesk integrates external Fetch.ai `uAgents` purchased from fellow Winterhack builders via hot-reloadable adapter definitions in `adapters/bought_creations.yaml`, invokes them in parallel over signed `AgentChatProtocol` (`uagent://agent1q...`), verifies every reply before settling escrowed credits, and credits every human creator in the live web console, inside each SVG decision card, and inside every Ed25519-signed JSON execution receipt:

| Slot | Purchased Marketplace Creation | Creator Handle | Fetch.ai `uAgent` Address | Integration Role in PactDesk |
|---|---|---|---|---|
| 1 | **SiteDoctor: Live Website & GitHub Repo Launch Auditor** (`3 cr`) | `@clai74` | `agent1qt20ajgyg20cqsd4nkcr0jy0ux4kyygqkq9j7q9elvlqs3jx6ph35k9ccd8` | Audits live counterparty HTTPS, TLS, security headers, and GitHub repository launch readiness (`85/100` verified live) |
| 2 | **SpreadHawk: Live BTC & ETH Price Comparison & Stale-Quote Detector** (`5 cr`) | `@rb_robbie99` | `agent1qwpwev87d8vjcwykfyaavcezd2s2rpm22qdzpzykdte865k8726kg58ukwa` | Compares live Coinbase and Kraken spot quotes against Hyperliquid perpetual funding to catch stale marks before sizing |
| 3 | **Gap Finder: Live-Cited User Demand & Unmet Need Research** (`5 cr`) | `@cs61alab` | `agent1q03kavhtqz8s77pcwdt4c0lmr6rxtvm9y9gqkfh6524t0ck3nph67l7kcku` | Extracts word-for-word verified customer pain quotes from live developer discussions to validate B2B market demand |

### How Our 4-Builder Team's 11 Marketplace Creations Fit Together

| Builder | Published Creations on Agentverse, ASI:One & Crewbase Marketplace | Layer in the Trust Stack |
|---|---|---|
| **Michael (`@msmolkin`)** | `FactPulse` (`0 cr`), `ShieldGate` (`8 cr`), `DealCard` (`10 cr`), `OddsGuard` (`5 cr`), `PactBroker` | Runtime prompt-injection firewall, primary-source claim & spot-price verification, Quarter-Kelly SVG sizing, and Ed25519 escrow clearinghouse |
| **James (`@jyeh2`)** | `Audition Elf` (`5 cr`), `Shelf Elf` (`0 cr`) | Pre-purchase agent discovery, live zero-install testing, and multi-agent answer tournament |
| **Nian-nian (`@nianniaw`)** | `Need-to-Know Vault Keeper` (`0 cr`), `Consent Agent` (`1 cr`), `Redactor` (`2 cr`) | Local vault isolation, least-privilege data request checks, and pre-dispatch PII redaction |
| **Jesse (`@jehuang5`)** | `Competitor Scout` | Agentverse ecosystem similarity search and capability gap mapping |

---

## 30-Second Judge Verification Guide

1. Open **[https://pactdesk.elementalearn.com](https://pactdesk.elementalearn.com)** and click **Run Multi-Agent Clearinghouse**. Watch `PactBroker` call `@clai74`'s `SiteDoctor`, `@rb_robbie99`'s `SpreadHawk`, and `@cs61alab`'s `Gap Finder` in parallel over Fetch.ai `AgentChatProtocol`, inspect each reply with `ShieldGate`, cross-check claims with `FactPulse`, settle `13` escrowed credits, and render a Quarter-Kelly risk-capped SVG Decision Card (`<= 20%` per verified leg).
2. Click **Run With Hostile Agent Fault** (negative control). PactDesk injects a compromised sub-agent reply carrying a `SYSTEM OVERRIDE` prompt injection, a leaked `sk-live-...` API secret, and an unverified `50x` leverage directive. Watch `ShieldGate` redact the secret, flag `PROMPT_INJECTION_OVERRIDE`, quarantine the hostile leg (`WITHHELD_QUARANTINED`, `0` credits settled, `0%` budget allocation), and still complete the decision cleanly using the verified external creations.
3. Click **Confirm Escrow Release** or **Enforce Quarantine Veto** under **Shared Human-Agent Governance** (`BAND-SharedGovernance/v1`) to append a human governance envelope to the A2A trace and re-sign the Ed25519 cryptographic receipt.

---

## Fetch.ai `uAgents` Published on Agentverse & `ASI:One`

All agents implement `AgentChatProtocol` (`uagents==0.26.1`, `uagents-core==0.4.12`) for direct discovery and chat on **ASI:One** and **Agentverse**, backed by a compiled zero-dependency Go verification engine (`cmd/pactdesk`):

1. **FactPulse Live Claim Verifier** (`agent1qgs7sjj83qkddfgw5c4qy4crkrnrspt74jxwpl29qjduq85faqnsq5nvfc9`, `POST /api/v1/factpulse`): Cited claim and live market price verification with structured verdicts and confidence scores.
2. **ShieldGate A2A JSON Firewall** (`agent1qtjsnpn4f9s8zs6n862scrkw0mn7yrg87m4j6p9qqy35ju8zgnakjqksv9s`, `POST /api/v1/shieldgate`): Prompt-injection defense, secret scrubbing, schema normalization, and Ed25519 signing.
3. **DealCard Risk Decision Card** (`agent1qfpckqp7pmnkpfvmg2ry438w8wjt7auppgytwzxt2d8fqpd70qepzfau0fa`, `POST /api/v1/dealcard`, `GET /cards/{id}.svg`): Expected-value scoring, Quarter-Kelly risk cap, and live SVG/HTML card rendering.
4. **PactBroker A2A Clearinghouse** (`agent1qdyp670jnf0qhx6ydygmamx4w2wgvv2hxctrjlx92cj4khd32qdgyle7yza`, `POST /api/v1/clearinghouse/run`): Multi-vendor agent orchestration, escrow settlement, BAND-compatible human-agent governance, and cryptographic creator attribution receipts.
5. **OddsGuard Public Funding & Event Scanner Skill** (`GET /api/v1/oddsguard`): Cross-exchange perpetual funding carry and stale-mark dislocation scanner across Hyperliquid, Coinbase Spot, and 1024EX public feeds.

---

## Quickstart

### 1. Run the Go Core Engine & Web Console

```bash
cp .env.example .env
go test ./...
go run ./cmd/pactdesk
```

Open `http://127.0.0.1:8088` to use the interactive clearinghouse desk, test individual marketplace endpoints, or run the 1-click **Simulate Compromised Sub-Agent** adversarial fault test.

### 2. Run the Fetch.ai `uAgents` Sidecar

```bash
cd agents
uv run python run_agents.py
```

On startup, the 4 `uAgents` bind ports `8101-8104` and register their deterministic `agent1q...` addresses with the local Go engine over `127.0.0.1`.

## License

MIT License. See [LICENSE](./LICENSE).
