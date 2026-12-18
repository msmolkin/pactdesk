"""Hardened Fetch.ai uAgents factory, ASI:One AgentChatProtocol handlers, and A2A peer client."""

from __future__ import annotations

import asyncio
from datetime import datetime, timezone
from typing import Any, Callable
from uuid import uuid4

import httpx
from uagents import Agent, Context, Model, Protocol
from uagents.communication import send_message
from uagents.resolver import GlobalResolver, Resolver, RulesBasedResolver
from uagents_core.contrib.protocols.chat import (
    ChatAcknowledgement,
    ChatMessage,
    EndSessionContent,
    StartSessionContent,
    TextContent,
    chat_protocol_spec,
)
from uagents_core.types import DeliveryStatus, MsgStatus


class A2AChatRequest(Model):
    target_address: str
    prompt: str
    endpoint_override: str = ""
    timeout_sec: float = 7.0


class A2AChatResponse(Model):
    ok: bool
    reply_text: str
    target_address: str
    broker_address: str
    session_id: str
    protocol_digest: str
    error: str = ""


class A2ADispatchTracker:
    """Correlates outbound AgentChatProtocol queries from PactBroker with async peer replies."""

    def __init__(self) -> None:
        self._waiters: dict[str, list[asyncio.Future[str]]] = {}

    def register_waiter(self, peer_address: str) -> asyncio.Future[str]:
        loop = asyncio.get_running_loop()
        fut: asyncio.Future[str] = loop.create_future()
        self._waiters.setdefault(peer_address.strip(), []).append(fut)
        return fut

    def resolve_if_waiting(self, sender_address: str, text: str, *, has_end_session: bool = False) -> bool:
        cleaned = text.strip()
        if not has_end_session and len(cleaned) < 130:
            lower = cleaned.lower().rstrip(".…! ")
            if lower in (
                "reading your message",
                "thinking",
                "working on it",
                "processing",
                "analyzing",
                "one moment",
            ) or "this usually takes about" in lower:
                return False
        queue = self._waiters.get(sender_address.strip())
        if not queue:
            return False
        while queue:
            fut = queue.pop(0)
            if not fut.done():
                fut.set_result(text)
                if not queue:
                    self._waiters.pop(sender_address.strip(), None)
                return True
        self._waiters.pop(sender_address.strip(), None)
        return False

    def discard_waiter(self, peer_address: str, fut: asyncio.Future[str]) -> None:
        queue = self._waiters.get(peer_address.strip())
        if not queue:
            return
        if fut in queue:
            queue.remove(fut)
        if not queue:
            self._waiters.pop(peer_address.strip(), None)


def create_hardened_agent(
    *,
    name: str,
    seed: str,
    port: int,
    endpoint: list[str] | None = None,
    loop: Any = None,
    **extra_kwargs: Any,
) -> Agent:
    """Instantiate a uAgents Agent with telemetry and local inspector publishing strictly disabled."""
    if extra_kwargs.get("report_events") is True:
        raise ValueError("Security policy violation: report_events=True is forbidden")
    if extra_kwargs.get("publish_agent_details") is True:
        raise ValueError("Security policy violation: publish_agent_details=True is forbidden")

    extra_kwargs.pop("report_events", None)
    extra_kwargs.pop("publish_agent_details", None)

    kwargs: dict[str, Any] = {
        "name": name,
        "seed": seed,
        "port": port,
        "report_events": False,
        "publish_agent_details": False,
        "mark_inactive_on_shutdown": bool(endpoint),
    }
    if endpoint:
        kwargs["endpoint"] = endpoint
    if loop is not None:
        kwargs["loop"] = loop
    kwargs.update(extra_kwargs)
    return Agent(**kwargs)


def extract_user_text(msg: ChatMessage) -> str:
    parts: list[str] = []
    for item in msg.content:
        if isinstance(item, TextContent) and item.text.strip():
            parts.append(item.text.strip())
    return "\n".join(parts).strip()


def sanitize_public_reply(text: str) -> str:
    return text.replace("\u2014", ", ").strip()


def build_chat_protocol(
    role_key: str,
    go_base_url: str,
    formatter: Callable[[dict[str, Any]], str],
    payload_builder: Callable[[str], tuple[str, dict[str, Any]]],
    a2a_tracker: A2ADispatchTracker | None = None,
) -> Protocol:
    """Create an ASI:One-compatible AgentChatProtocol forwarding requests to the Go PactDesk engine."""
    proto = Protocol(spec=chat_protocol_spec)
    base = go_base_url.rstrip("/")

    @proto.on_message(ChatMessage)
    async def handle_chat(ctx: Context, sender: str, msg: ChatMessage) -> None:
        await ctx.send(
            sender,
            ChatAcknowledgement(
                timestamp=datetime.now(timezone.utc),
                acknowledged_msg_id=msg.msg_id,
            ),
        )

        prompt = extract_user_text(msg)
        has_end = any(isinstance(c, EndSessionContent) for c in msg.content)

        # If PactBroker is awaiting an A2A specialist response from `sender`, resolve the pending future
        # immediately rather than treating the peer's answer as a recursive clearinghouse user request.
        if a2a_tracker is not None and prompt:
            if a2a_tracker.resolve_if_waiting(sender, prompt, has_end_session=has_end):
                return
            if sender.strip() in a2a_tracker._waiters:
                # Transient status message ("Reading your message...") while waiter is still active; ignore and keep waiting.
                return

        if not prompt:
            has_start = any(isinstance(c, StartSessionContent) for c in msg.content)
            greeting = (
                f"PactDesk {role_key} uAgent ready. Send a prompt to run live verification."
                if has_start
                else "Please include a non-empty text prompt."
            )
            await ctx.send(
                sender,
                ChatMessage(
                    timestamp=datetime.now(timezone.utc),
                    msg_id=uuid4(),
                    content=[TextContent(type="text", text=greeting)],
                ),
            )
            return

        prompt = prompt[:1500]
        reply_text = "Service temporarily unavailable; please retry."
        try:
            path, body = payload_builder(prompt)
            async with httpx.AsyncClient(timeout=14.0) as client:
                resp = await client.post(f"{base}{path}", json=body)
                resp.raise_for_status()
                reply_text = sanitize_public_reply(formatter(resp.json()))
        except Exception:
            # Never leak internal stack traces or filesystem paths to external callers.
            reply_text = (
                f"PactDesk {role_key} encountered a transient upstream timeout while processing your request."
            )

        await ctx.send(
            sender,
            ChatMessage(
                timestamp=datetime.now(timezone.utc),
                msg_id=uuid4(),
                content=[
                    TextContent(type="text", text=reply_text),
                    EndSessionContent(type="end-session"),
                ],
            ),
        )

    @proto.on_message(ChatAcknowledgement)
    async def handle_ack(ctx: Context, sender: str, msg: ChatAcknowledgement) -> None:
        _ = (ctx, sender, msg)

    return proto


async def query_remote_chat_uagent(
    *,
    broker_agent: Agent,
    tracker: A2ADispatchTracker,
    req: A2AChatRequest,
) -> A2AChatResponse:
    """Send a signed AgentChatProtocol message from PactBroker to a target uAgent and await its reply."""
    target = req.target_address.strip()
    prompt = req.prompt.strip()[:1500]
    digest = f"proto:{chat_protocol_spec.digest}"
    session_str = str(uuid4())

    if not target.startswith("agent1q"):
        return A2AChatResponse(
            ok=False,
            reply_text="",
            target_address=target,
            broker_address=broker_agent.address,
            session_id=session_str,
            protocol_digest=digest,
            error="target_address must be a valid bech32 agent1q address",
        )
    if target == broker_agent.address:
        return A2AChatResponse(
            ok=False,
            reply_text="",
            target_address=target,
            broker_address=broker_agent.address,
            session_id=session_str,
            protocol_digest=digest,
            error="refusing recursive self-query to broker address",
        )

    timeout = max(1.5, min(float(req.timeout_sec or 14.0), 20.0))
    resolver: Resolver
    if req.endpoint_override.strip():
        resolver = RulesBasedResolver({target: req.endpoint_override.strip()})
    else:
        resolver = GlobalResolver()

    outbound_msg = ChatMessage(
        timestamp=datetime.now(timezone.utc),
        msg_id=uuid4(),
        content=[
            TextContent(type="text", text=prompt),
        ],
    )

    waiter = tracker.register_waiter(target)
    try:
        delivery = await send_message(
            destination=target,
            message=outbound_msg,
            sender=broker_agent._identity,
            resolver=resolver,
            timeout=int(timeout) + 2,
            sync=False,
        )
        if isinstance(delivery, MsgStatus) and delivery.status == DeliveryStatus.FAILED:
            return A2AChatResponse(
                ok=False,
                reply_text="",
                target_address=target,
                broker_address=broker_agent.address,
                session_id=session_str,
                protocol_digest=digest,
                error=f"uAgent envelope delivery failed: {delivery.detail}",
            )
        if isinstance(delivery, ChatMessage):
            txt = sanitize_public_reply(extract_user_text(delivery))
            if txt:
                return A2AChatResponse(
                    ok=True,
                    reply_text=txt,
                    target_address=target,
                    broker_address=broker_agent.address,
                    session_id=session_str,
                    protocol_digest=digest,
                )

        reply = await asyncio.wait_for(waiter, timeout=timeout)
        return A2AChatResponse(
            ok=True,
            reply_text=sanitize_public_reply(reply),
            target_address=target,
            broker_address=broker_agent.address,
            session_id=session_str,
            protocol_digest=digest,
        )
    except asyncio.TimeoutError:
        return A2AChatResponse(
            ok=False,
            reply_text="",
            target_address=target,
            broker_address=broker_agent.address,
            session_id=session_str,
            protocol_digest=digest,
            error="timed out waiting for remote uAgent ChatMessage reply",
        )
    except Exception:
        return A2AChatResponse(
            ok=False,
            reply_text="",
            target_address=target,
            broker_address=broker_agent.address,
            session_id=session_str,
            protocol_digest=digest,
            error="uAgent A2A transport exception",
        )
    finally:
        tracker.discard_waiter(target, waiter)


def format_factpulse(data: dict[str, Any]) -> str:
    sources = ", ".join(s.get("url", "") for s in data.get("sources", [])[:3] if s.get("url"))
    return (
        f"Verdict: {data.get('verdict')} (confidence {float(data.get('confidence', 0)) * 100:.0f}%)\n"
        f"Summary: {data.get('summary')}\n"
        f"Sources: {sources or 'N/A'}"
    )


def format_shieldgate(data: dict[str, Any]) -> str:
    flags = ", ".join(data.get("threat_flags") or []) or "NONE"
    return (
        f"Safe: {data.get('safe')} | Quarantined: {data.get('quarantined')} | "
        f"Reliability: {data.get('reliability_score')}/100\n"
        f"Threat Flags: {flags}\n"
        f"Structured JSON: {data.get('structured_data')}\n"
        f"Signature: {str(data.get('receipt_sig', ''))[:44]}..."
    )


def format_dealcard(data: dict[str, Any]) -> str:
    return (
        f"Recommended: {data.get('recommended_option')}\n"
        f"EV Score: {data.get('expected_value_score')}/100 | "
        f"Quarter-Kelly Risk Cap: {data.get('risk_cap_allocation_pct')}%\n"
        f"Rationale: {data.get('rationale')}\n"
        f"Live SVG Card: {data.get('card_svg_url')}\n"
        f"Interactive Card: {data.get('card_html_url')}"
    )


def format_broker(data: dict[str, Any]) -> str:
    card = data.get("decision_card") or {}
    creators = "; ".join(data.get("creator_credits") or []) or "Local staging specialists"
    return (
        f"Clearinghouse Run: {data.get('run_id')} (Ed25519 valid: {data.get('signature_valid')})\n"
        f"Escrowed: {data.get('total_credits_escrowed')} cr | "
        f"Settled: {data.get('total_credits_settled')} cr | "
        f"Quarantined Legs: {data.get('quarantined_count')}\n"
        f"Marketplace Creators Credited: {creators}\n"
        f"Recommended Allocation: {card.get('recommended_option')} "
        f"(Cap {card.get('risk_cap_allocation_pct')}%) -> {card.get('card_svg_url')}"
    )
