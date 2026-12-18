"""Register PactDesk uAgents on Agentverse strictly inside the official Winterhack window."""

from __future__ import annotations

import argparse
from datetime import datetime, timedelta, timezone
import os
from pathlib import Path
import sys

from uagents_core.identity import Identity
from uagents_core.utils.registration import (
    RegistrationRequestCredentials,
    register_chat_agent,
)

from run_agents import AGENT_SPECS, DEV_SEED_PREFIX, load_seeds

PT_TZ = timezone(timedelta(hours=-8))
WINDOW_START_PT = datetime(2026, 12, 18, 12, 0, 0, tzinfo=PT_TZ)
WINDOW_END_PT = datetime(2026, 12, 18, 18, 0, 0, tzinfo=PT_TZ)


def check_hacking_window(now_utc: datetime | None = None, allow_outside: bool = False) -> None:
    """Refuse to create public Agentverse registrations outside Fri Dec 18 12:00-18:00 PT."""
    if allow_outside:
        return
    current = (now_utc or datetime.now(timezone.utc)).astimezone(PT_TZ)
    if current < WINDOW_START_PT or current > WINDOW_END_PT:
        raise RuntimeError(
            f"Refusing Agentverse registration outside official hacking window "
            f"({WINDOW_START_PT.isoformat()} to {WINDOW_END_PT.isoformat()}). "
            f"Current PT time: {current.isoformat()}."
        )


def check_non_dev_seeds(seeds: dict[str, str]) -> None:
    """Refuse to register agents on live Agentverse using fallback public dev seeds."""
    for key, val in seeds.items():
        if val.startswith(DEV_SEED_PREFIX) or len(val.strip()) < 24:
            raise RuntimeError(
                f"Refusing live Agentverse registration: agent '{key}' is using a fallback dev seed. "
                f"Provision high-entropy seeds in UAGENTS_SEEDS_FILE (chmod 600) first."
            )


def resolve_agentverse_name(spec: dict[str, object]) -> str:
    return str(spec.get("agentverse_name") or spec["title"])


def build_agent_readme(spec: dict[str, object]) -> str:
    prompts = spec.get("starter_prompts") or []
    return (
        f"# {spec['title']}\n\n"
        f"{spec['description']}\n\n"
        f"## Example Prompts\n"
        + "\n".join(f"- `{p}`" for p in prompts)  # type: ignore[union-attr]
    )


def load_agentverse_key() -> str:
    key_file = os.environ.get(
        "AGENTVERSE_API_KEY_FILE",
        str(Path.home() / ".secrets" / "winterhack_agentverse_key"),
    )
    p = Path(key_file)
    if p.is_file():
        return p.read_text(encoding="utf-8").strip()
    return os.environ.get("AGENTVERSE_API_KEY", "").strip()


def main() -> int:
    parser = argparse.ArgumentParser(description="Register PactDesk uAgents on Agentverse in-window")
    parser.add_argument("--public-base-url", required=True, help="HTTPS public base URL hosting /uagents/submit")
    parser.add_argument("--dry-run", action="store_true", help="Print addresses and webhook URL without calling Agentverse")
    parser.add_argument("--allow-outside-window", action="store_true", help="Override official Dec 18 12-6 PM PT window guard")
    args = parser.parse_args()

    public_base = args.public_base_url.strip().rstrip("/")
    if not public_base.startswith("https://"):
        print("ERROR: --public-base-url must start with https://", file=sys.stderr)
        return 2

    webhook = f"{public_base}/uagents/submit"
    seeds = load_seeds()
    if args.dry_run:
        using_dev = any(v.startswith(DEV_SEED_PREFIX) for v in seeds.values())
        print(f"DRY RUN (zero network calls; high_entropy_seeds={not using_dev}):")
        for spec in AGENT_SPECS:
            ident = Identity.from_seed(seeds[spec["key"]], 0)
            print(f"  {spec['key']}: {ident.address} -> {webhook}")
        return 0

    check_hacking_window(allow_outside=args.allow_outside_window)
    check_non_dev_seeds(seeds)
    api_key = load_agentverse_key()
    if not api_key:
        print("ERROR: Agentverse API key not found in AGENTVERSE_API_KEY_FILE", file=sys.stderr)
        return 2

    for spec in AGENT_SPECS:
        key = spec["key"]
        seed = seeds[key]
        ident = Identity.from_seed(seed, 0)
        reg_name = resolve_agentverse_name(spec)
        readme = build_agent_readme(spec)
        ok = register_chat_agent(
            name=reg_name,
            endpoint=webhook,
            active=True,
            credentials=RegistrationRequestCredentials(
                agentverse_api_key=api_key,
                agent_seed_phrase=seed,
            ),
            track_interactions=False,
            description=spec["description"],
            readme=readme,
            starter_prompts=spec["starter_prompts"],
        )
        print(f"Registered {reg_name} ({ident.address}) -> ok={ok}")

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
