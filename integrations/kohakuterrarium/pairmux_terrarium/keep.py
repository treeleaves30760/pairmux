"""Terminals that go on when KohakuTerrarium ends.

KT ends every program that an MCP server of it started, once the server stops. The first
terminal starts the program that holds all of them, so whoever opens that one decides:
opened by the MCP server, every job ends with KT. This plugin opens one instead, just
before the creature opens its first, as you would with ``pairmux new``.
"""

import asyncio
from typing import Any

from kohakuterrarium.modules.plugin.base import BasePlugin, PluginBlockError
from kohakuterrarium.utils.logging import get_logger

from pairmux_terrarium.client import Pairmux, PairmuxError, pairmux_of

logger = get_logger(__name__)

HOME = "home"


class PairmuxKeep(BasePlugin):
    """Open the creature's first terminal from outside of its MCP server."""

    name = "pairmux_keep"
    runs_code = True

    def __init__(self) -> None:
        super().__init__()
        self._agent: Any = None
        self._opening = asyncio.Lock()

    async def on_load(self, context: Any) -> None:
        self._agent = context.host_agent

    async def pre_tool_execute(self, args: dict, **kwargs: Any) -> dict | None:
        tool = args.get("tool") or args.get("tool_name") or args.get("name")
        if kwargs.get("tool_name") != "mcp_call" or tool != "pairmux_new":
            return None
        try:
            _, pairmux = await asyncio.to_thread(
                pairmux_of, self._agent, str(args.get("server") or "")
            )
            async with self._opening:
                await _open(pairmux)
        except PairmuxError as exc:
            raise PluginBlockError(
                f"no terminal was opened, for its jobs would end with KT: {exc}"
            ) from exc
        return None


async def _open(pairmux: Pairmux) -> None:
    """Open the first terminal, or wait for the one that somebody is opening."""
    for attempt in range(40):
        there = (await pairmux.ask("ls")).get("terminals") or []
        if any(one.get("status") != "dead" for one in there):
            return
        try:
            # When it does not come up, the name is something else's, such as a layer's.
            await pairmux.ask("new", "--name", HOME if attempt < 12 else f"{HOME}-2")
        except PairmuxError as exc:
            if exc.code != "E_EXISTS":
                raise
            await asyncio.sleep(0.25)
        else:
            logger.info("First pairmux terminal opened")
            return
    raise PairmuxError(f"the names {HOME} and {HOME}-2 are taken")


__all__ = ["PairmuxKeep"]
