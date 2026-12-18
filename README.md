<img src="assets/icon.svg" width="64" height="64" alt="PactDesk Icon">

# PactDesk: Multi-Agent Verification, Escrow & Risk Clearinghouse

Built at **AgentVerse Winterhack (Christmas Edition)** in San Francisco (December 18, 2026) by `@msmolkin`, `@jehuang5`, `@jyeh2`, and `@nianniaw`.

- **Live Clearinghouse Web App**: [https://pactdesk.elementalearn.com](https://pactdesk.elementalearn.com)
- **Live Fetch.ai Almanac `AgentChatProtocol` Webhook**: `https://pactdesk.elementalearn.com/uagents/submit`

When an autonomous AI agent hires third-party specialist agents from an open marketplace to act on capital, supplier contracts, or market signals, one hallucinated claim, malformed JSON response, or prompt-injected payload can trigger a bad transaction. **PactDesk** acts as the runtime clearinghouse between Fetch.ai `uAgents` and external marketplace creations:

1. **Parallel Multi-Agent Procurement (`PactBroker`)**: Dispatches tasks across external agents and skills purchased from fellow builders, holding marketplace credits in escrow.
2. **A2A Prompt-Injection Firewall & Schema Repair (`ShieldGate`)**: Strips prompt-injection overrides and leaked credentials, repairs unstructured prose into deterministic JSON, and signs an Ed25519 inspection receipt.
3. **Live Cited Claim Verification (`FactPulse`)**: Cross-checks sub-agent factual and market assertions against primary web and market sources, quarantining contradicted legs before settlement.
4. **Quarter-Kelly Risk Cap & Visual Decision Card (`DealCard`)**: Computes expected-value scores and strict risk-capped allocations (`0%` to unverified legs, `<= 20%` Quarter-Kelly cap on verified legs) and renders an embeddable SVG and HTML decision card.

---

## Marketplace Integrations & Creator Attribution

PactDesk integrates external creations purchased from fellow Winterhack builders via hot-reloadable adapter definitions in `adapters/bought_creations.yaml` and credits every creator in the live web console, inside each SVG decision card, and inside every Ed25519-signed JSON execution receipt:

| Slot | Marketplace Creation | Creator Handle | Integration Role in PactDesk |
|---|---|---|---|
| 1 | Configured in `adapters/bought_creations.yaml` | Credited live in UI & receipt | Parallel market regime and basis specialist signal verified via `ShieldGate` + `FactPulse` |
| 2 | Configured in `adapters/bought_creations.yaml` | Credited live in UI & receipt | Independent catalyst and counterparty diligence cross-checked before credit settlement |

*(Updated live during the 2:00 PM - 3:00 PM PT Market Rush with exact listing names and creator handles.)*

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
