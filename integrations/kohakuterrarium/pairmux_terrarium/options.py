"""The settings of a creature that is an agent in a terminal: ``controller.extra_body``."""

import re
import shlex
from dataclasses import dataclass
from typing import Any

from pairmux_terrarium.client import PairmuxError


@dataclass(frozen=True)
class AgentOptions:
    # How the agent is started: ("claude",), ("alc", "opencode"), ...
    program: tuple[str, ...] = ()
    pairmux: str = "pairmux"
    layer: str = "kt"
    size: str = "160x200"
    # The terminal stays when KT ends or the session is closed.
    keep: bool = True
    interrupt_keys: tuple[str, ...] = ("Escape",)
    # An agent that hands in its answer: how long its screen stands still before the
    # user is asked what to do.
    still_seconds: int = 60
    # Variables with a secret, which KT gives to no program unless they are named.
    pass_env: tuple[str, ...] = ()


def _words(value: Any, key: str) -> tuple[str, ...]:
    if isinstance(value, str):
        value = shlex.split(value) if key == "program" else [value]
    if isinstance(value, list) and all(isinstance(one, str) and one for one in value):
        return tuple(value)
    raise PairmuxError(f"extra_body.{key} must be a text or a list of texts")


def parse_options(extra_body: dict[str, Any] | None) -> AgentOptions:
    """Check the settings; keys of others are left alone."""
    body, own = dict(extra_body or {}), {}
    for key in ("program", "interrupt_keys", "pass_env"):
        if body.get(key) is not None:
            own[key] = _words(body[key], key)
    for key, form in (
        ("pairmux", r".+"),
        ("layer", r"[a-z0-9][a-z0-9_-]{0,31}"),
        ("size", r"[0-9]+x[0-9]+"),
    ):
        if body.get(key) is not None:
            if not re.fullmatch(form, str(body[key])):
                raise PairmuxError(f"extra_body.{key} cannot be {body[key]!r}")
            own[key] = str(body[key])
    if body.get("keep") is not None:
        if not isinstance(body["keep"], bool):
            raise PairmuxError("extra_body.keep must be true or false")
        own["keep"] = body["keep"]
    if (still := body.get("still_seconds")) is not None:
        if isinstance(still, bool) or not isinstance(still, int) or still < 1:
            raise PairmuxError("extra_body.still_seconds must be a number from 1")
        own["still_seconds"] = still
    if not own.get("program"):
        raise PairmuxError(
            "extra_body.program names no agent: for example [alc, opencode]"
        )
    return AgentOptions(**own)


__all__ = ["AgentOptions", "parse_options"]
