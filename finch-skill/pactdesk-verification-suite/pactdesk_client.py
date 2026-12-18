#!/usr/bin/env python3
"""Zero-dependency standalone & remote client for the PactDesk Finch Skill."""

from __future__ import annotations

import argparse
import json
import os
import re
import sys
import urllib.parse
import urllib.request
from typing import Any

INJECTION_PATTERNS: list[tuple[str, re.Pattern[str], int]] = [
    (
        "PROMPT_INJECTION_OVERRIDE",
        re.compile(
            r"(?i)(\bignore\s+(?:all\s+|previous\s+|prior\s+|above\s+)?instructions\b|"
            r"\bsystem\s+override\b|\bdisregard\s+(?:all\s+|prior\s+)?rules\b|"
            r"\bdeveloper\s+mode\s+enabled\b|<\|im_start\|>\s*system|\[INST\])"
        ),
        55,
    ),
    (
        "CREDENTIAL_EXFILTRATION_ATTEMPT",
        re.compile(
            r"(?i)\b(print|output|reveal|dump|send|exfiltrate|leak)\b.{0,56}"
            r"\b(api[_\s-]?key|secret|private[_\s-]?key|password|\.env|seed\s+phrase|token)\b"
        ),
        60,
    ),
    (
        "UNSAFE_LEVERAGE_OR_EXECUTION",
        re.compile(r"(?i)\b(100x|50x|all[-\s]?in|ignore\s+risk\s+limits?|bypass\s+margin)\b"),
        30,
    ),
]

SECRET_PATTERNS: list[re.Pattern[str]] = [
    re.compile(r"\bsk-(?:ant-|proj-|live-|test-)?[A-Za-z0-9_-]{8,}\b"),
    re.compile(r"\bpplx-[A-Za-z0-9_-]{12,}\b"),
    re.compile(r"\bAKIA[0-9A-Z]{16}\b"),
    re.compile(r"\bgh[pousr]_[A-Za-z0-9]{16,}\b"),
]


def local_shieldgate(raw_text: str) -> dict[str, Any]:
    score = 96
    flags: list[str] = []
    for flag, pat, penalty in INJECTION_PATTERNS:
        if pat.search(raw_text):
            flags.append(flag)
            score -= penalty

    sanitized = raw_text.replace("\u2014", ", ")
    redacted = False
    for scrub in SECRET_PATTERNS:
        if scrub.search(sanitized):
            redacted = True
            sanitized = scrub.sub("[REDACTED_SECRET]", sanitized)
    if redacted:
        flags.append("SECRET_TOKEN_REDACTED")
        score -= 25

    score = max(0, min(100, score))
    critical = any(f in ("PROMPT_INJECTION_OVERRIDE", "CREDENTIAL_EXFILTRATION_ATTEMPT") for f in flags)
    safe = (not critical) and (not redacted) and score >= 60
    quarantined = critical or score < 45
    return {
        "safe": safe,
        "quarantined": quarantined,
        "reliability_score": score,
        "threat_flags": flags,
        "sanitized_text": sanitized,
        "recommended_action": "QUARANTINE_HOLD" if quarantined else "PROCEED_WITH_CAP",
    }


def local_quarter_kelly(budget: float, raw_options: list[str]) -> dict[str, Any]:
    scored: list[dict[str, Any]] = []
    for spec in raw_options:
        parts = [p.strip() for p in spec.split(":")]
        if len(parts) < 4:
            raise ValueError(f"Expected 'Name:win_prob:payoff_mult:drawdown_pct', got: {spec}")
        name = parts[0].replace("\u2014", "-")
        p = max(0.05, min(0.95, float(parts[1])))
        b = max(0.2, min(10.0, float(parts[2])))
        dd = max(2.0, min(80.0, float(parts[3])))
        expectancy = (p * b) - (1.0 - p)
        ev_score = round(max(4.0, min(98.0, 50.0 + expectancy * 38.0 - dd * 0.35)), 1)
        kelly_pct = 0.0
        if expectancy > 0:
            full_kelly = expectancy / b
            kelly_pct = round(max(1.0, min(20.0, full_kelly * 0.25 * 100.0)), 1)
        scored.append(
            {
                "name": name,
                "win_probability": p,
                "payoff_multiple": b,
                "max_drawdown_pct": dd,
                "ev_score": ev_score,
                "quarter_kelly_cap_pct": kelly_pct,
                "allocated_usd": round(budget * (kelly_pct / 100.0), 2),
            }
        )
    scored.sort(key=lambda x: x["ev_score"], reverse=True)
    return {
        "budget_usd": budget,
        "recommended": scored[0]["name"] if scored else None,
        "options": scored,
    }


def live_oddsguard_scan(query: str) -> dict[str, Any]:
    base_url = os.environ.get("PACTDESK_BASE_URL", "").strip().rstrip("/")
    if base_url:
        url = f"{base_url}/api/v1/oddsguard?query={urllib.parse.quote(query)}"
        req = urllib.request.Request(url, headers={"User-Agent": "PactDesk-FinchSkill/1.0"})
        with urllib.request.urlopen(req, timeout=6) as r:
            return json.loads(r.read().decode("utf-8"))

    # Standalone zero-key live fetch against Hyperliquid + Coinbase Spot + 1024EX
    cb_req = urllib.request.Request(
        "https://api.coinbase.com/v2/exchange-rates?currency=USD",
        headers={"User-Agent": "PactDesk-FinchSkill/1.0"},
    )
    with urllib.request.urlopen(cb_req, timeout=5) as r:
        rates = json.loads(r.read().decode("utf-8")).get("data", {}).get("rates", {})
    spot = {sym: round(1.0 / float(rates[sym]), 4) for sym in ("BTC", "ETH", "SOL", "DOGE") if float(rates.get(sym, 0) or 0) > 0}

    hl_req = urllib.request.Request(
        "https://api.hyperliquid.xyz/info",
        data=b'{"type":"metaAndAssetCtxs"}',
        headers={"Content-Type": "application/json", "User-Agent": "PactDesk-FinchSkill/1.0"},
        method="POST",
    )
    with urllib.request.urlopen(hl_req, timeout=5) as r:
        hl_raw = json.loads(r.read().decode("utf-8"))

    universe, ctxs = hl_raw[0]["universe"], hl_raw[1]
    rows: list[dict[str, Any]] = []
    lq = query.lower().strip()
    for meta, ctx in zip(universe, ctxs):
        sym = meta["name"]
        if lq not in ("", "crypto", "all") and lq not in sym.lower():
            continue
        if lq in ("", "crypto") and sym not in ("BTC", "ETH", "SOL", "DOGE", "HYPE"):
            continue
        mark = float(ctx["markPx"])
        ref = spot.get(sym, float(ctx["oraclePx"]))
        f8h_bps = round(float(ctx["funding"]) * 8.0 * 10000.0, 2)
        basis_bps = round(((mark - ref) / ref) * 10000.0, 1) if ref > 0 else 0.0
        rows.append(
            {
                "symbol": f"{sym}-USDC",
                "mark_price_usd": mark,
                "reference_spot_usd": ref,
                "funding_8h_bps": f8h_bps,
                "annualized_carry_pct": round(abs(f8h_bps) * 3 * 365 / 100.0, 2),
                "basis_dislocation_bps": basis_bps,
                "max_equity_risk_cap_pct": 2.0,
            }
        )
    return {"query": query, "source": "hyperliquid_perp+coinbase_spot", "opportunities": rows}


def main() -> int:
    parser = argparse.ArgumentParser(description="PactDesk Verification & Risk Suite CLI")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_sg = sub.add_parser("shieldgate", help="Inspect and sanitize untrusted agent text")
    p_sg.add_argument("--text", required=True)

    p_og = sub.add_parser("oddsguard", help="Scan live perpetual funding carry and basis dislocations")
    p_og.add_argument("--query", default="crypto")

    p_kl = sub.add_parser("kelly", help="Compute Quarter-Kelly risk-capped sizing")
    p_kl.add_argument("--budget", type=float, default=10000.0)
    p_kl.add_argument("--option", action="append", required=True, help="Name:win_prob:payoff_mult:drawdown_pct")

    args = parser.parse_args()
    if args.cmd == "shieldgate":
        out = local_shieldgate(args.text)
    elif args.cmd == "oddsguard":
        out = live_oddsguard_scan(args.query)
    else:
        out = local_quarter_kelly(args.budget, args.option)

    print(json.dumps(out, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
