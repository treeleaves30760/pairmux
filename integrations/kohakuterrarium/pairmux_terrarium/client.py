"""Ask pairmux about a terminal, as the pairmux MCP server of a creature would."""

import asyncio
import json
import os
import re
import shutil
import sys
from collections.abc import Iterable, Mapping
from dataclasses import dataclass
from typing import Any

from kohakuterrarium.mcp.entry.server import MCPServerConfig

# A terminal, or one that an agent in a terminal opened: train, train/eval.
_TERMINAL = re.compile(r"[A-Za-z0-9][A-Za-z0-9_-]*(?:/[A-Za-z0-9][A-Za-z0-9_-]*)*")
_NO_WINDOW = 0x08000000 if sys.platform == "win32" else 0


class PairmuxError(Exception):
    """What went wrong, in words for the model. ``code`` is pairmux's own."""

    def __init__(self, message: str, code: str = "") -> None:
        super().__init__(message)
        self.code = code


def valid_terminal(name: str) -> bool:
    return _TERMINAL.fullmatch(name) is not None


@dataclass(frozen=True)
class Pairmux:
    """How one creature reaches its terminals."""

    command: tuple[str, ...]
    env: Mapping[str, str]
    layer: str = ""

    def address(self, terminal: str) -> str:
        """The terminal as seen from outside of the creature's layer.

        The layer always comes first, so nothing outside of it can be named.
        """
        if not valid_terminal(terminal):
            raise PairmuxError(
                f"{terminal!r} is not a terminal; use its name as pairmux_new gave it"
            )
        return f"{self.layer}/{terminal}" if self.layer else terminal

    async def ask(self, *args: str) -> dict[str, Any]:
        """Run pairmux and return its reply. The program ends with this call."""
        program = shutil.which(self.command[0], path=self.env.get("PATH"))
        if program is None:
            raise PairmuxError(f"the program {self.command[0]} was not found")
        try:
            process = await asyncio.create_subprocess_exec(
                program,
                *self.command[1:],
                "--json",
                *args,
                stdin=asyncio.subprocess.DEVNULL,
                stdout=asyncio.subprocess.PIPE,
                stderr=asyncio.subprocess.PIPE,
                env=dict(self.env),
                creationflags=_NO_WINDOW,
                limit=1 << 24,
            )
        except OSError as exc:
            raise PairmuxError(f"{program} did not start: {exc}") from exc
        try:
            out, err = await process.communicate()
        finally:
            if process.returncode is None:
                process.kill()
                await process.wait()
        try:
            reply = json.loads(out)
        except ValueError:
            said = (err or out).decode(errors="replace").strip()[-300:]
            raise PairmuxError(f"pairmux gave no reply: {said}") from None
        if not isinstance(reply, dict):
            raise PairmuxError("pairmux gave a reply of an unknown form")
        if problem := reply.get("error"):
            raise PairmuxError(
                str(problem.get("message") or "pairmux failed"),
                str(problem.get("code") or ""),
            )
        return reply


def _own_environment(own: Mapping[str, str]) -> dict[str, str]:
    """The variables that KT gives an MCP server with these of its ``own``."""
    try:
        from kohakuterrarium.mcp.connect.program import server_environment
    except ImportError:
        return {**os.environ, **own}
    return server_environment(dict(own))


def _serving(args: Iterable[str]) -> tuple[list[str], str] | None:
    """What comes before ``mcp serve`` in ``args``, and the layer named after it."""
    args = list(args)
    for at in range(len(args) - 1):
        if args[at : at + 2] == ["mcp", "serve"]:
            break
    else:
        return None
    layer, rest = "", args[at + 2 :]
    for number, arg in enumerate(rest):
        if arg == "--layer" and number + 1 < len(rest):
            layer = rest[number + 1]
        elif arg.startswith("--layer="):
            layer = arg.partition("=")[2]
    return args[:at], layer


def _reads(server: Any) -> bool:
    entry = server.entry
    return bool(
        server.enabled
        and entry.get("command")
        and _serving(str(arg) for arg in entry.get("args") or ())
    )


def pairmux_of(agent: Any, server: str = "") -> tuple[str, Pairmux]:
    """The pairmux server of a creature, by name or the only one, and how to ask it.

    Blocking: KT may look up the environment of the user's shell.
    """
    servers = agent.mcp_servers()
    fitting = [name for name, one in servers.items() if _reads(one)]
    if server and server not in fitting:
        raise PairmuxError(f"{server!r} is not a pairmux server of this creature")
    if not fitting:
        raise PairmuxError(
            "this creature has no MCP server that runs `pairmux mcp serve`"
        )
    if not server and len(fitting) > 1:
        raise PairmuxError(f"name one server: {', '.join(sorted(fitting))}")
    name = server or fitting[0]
    config = MCPServerConfig.from_entry(servers[name].entry)
    before, layer = _serving(config.args) or ([], "")
    if layer and not valid_terminal(layer):
        raise PairmuxError(f"{layer!r} is not the name of a layer")
    command = (os.path.expanduser(config.command), *before)
    return name, Pairmux(command, _own_environment(config.env), layer)
