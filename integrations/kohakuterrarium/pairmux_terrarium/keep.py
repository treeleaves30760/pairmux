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

from pairmux_terrarium.client import PairmuxError, pairmux_of

logger = get_logger(__name__)

HOME = "home"


class PairmuxKeep(BasePlugin):
    """Open the creature's first terminal from outside of its MCP server."""

    name = "pairmux_keep"
    runs_code = True

    def __init__(self) -> None:
        super().__init__()
        self._agent: Any = None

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
            there = (await pairmux.ask("ls")).get("terminals") or []
            if all(one.get("status") == "dead" for one in there):
                await pairmux.ask("new", "--name", HOME)
                logger.info("First pairmux terminal opened", server=args.get("server"))
        except PairmuxError as exc:
            if exc.code != "E_EXISTS":
                raise PluginBlockError(
                    f"no terminal was opened, for its jobs would end with KT: {exc}"
                ) from exc
        return None


__all__ = ["PairmuxKeep"]
