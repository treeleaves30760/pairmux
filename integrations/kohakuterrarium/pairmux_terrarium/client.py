"""Ask pairmux about a terminal, as the pairmux MCP server of a creature would.

``pairmux mcp serve [--layer NAME] -- COMMAND`` runs one command as the client of that
server. So the command line of the server, as the creature's config has it, is all that
is needed, and pairmux itself decides what the creature may reach.
"""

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

_NO_WINDOW = 0x08000000 if sys.platform == "win32" else 0
# The first version whose ``report`` takes a file.
REPORTS_FILES = (1, 21)
_TOO_OLD = "this needs pairmux 1.20.0 or newer: the user can run `pairmux update`"


class PairmuxError(Exception):
    """What went wrong, in words for the model. ``code`` is pairmux's own."""

    def __init__(self, message: str, code: str = "") -> None:
        super().__init__(message)
        self.code = code


@dataclass(frozen=True)
class Pairmux:
    """The pairmux MCP server of one creature: how it is started."""

    command: tuple[str, ...]
    env: Mapping[str, str]

    def finds(self, program: str) -> str | None:
        """Where a program is that a terminal of this client would start by name."""
        return shutil.which(program, path=self.env.get("PATH"))

    async def version(self) -> tuple[int, ...]:
        """The version of pairmux, or nothing for one that was built by hand."""
        program = self.finds(self.command[0])
        if program is None:
            raise PairmuxError(f"the program {self.command[0]} was not found")
        process = await asyncio.create_subprocess_exec(
            program,
            "version",
            stdin=asyncio.subprocess.DEVNULL,
            stdout=asyncio.subprocess.PIPE,
            env=dict(self.env),
            creationflags=_NO_WINDOW,
        )
        said, _ = await process.communicate()
        found = re.fullmatch(r"v?(\d+)\.(\d+)\.(\d+)", said.decode().strip())
        return tuple(int(one) for one in found.groups()) if found else ()

    async def ask(self, *args: str, stdin: str | None = None) -> dict[str, Any]:
        """Run one pairmux command as the creature. The program ends with this call."""
        program = self.finds(self.command[0])
        if program is None:
            raise PairmuxError(f"the program {self.command[0]} was not found")
        try:
            process = await asyncio.create_subprocess_exec(
                program,
                *self.command[1:],
                "--",
                *args,
                stdin=asyncio.subprocess.DEVNULL
                if stdin is None
                else asyncio.subprocess.PIPE,
                stdout=asyncio.subprocess.PIPE,
                stderr=asyncio.subprocess.PIPE,
                env=dict(self.env),
                creationflags=_NO_WINDOW,
            )
        except (OSError, ValueError) as exc:
            raise PairmuxError(f"{program} did not start: {exc}") from exc
        try:
            out, err = await process.communicate(
                None if stdin is None else stdin.encode(errors="replace")
            )
        finally:
            if process.returncode is None:
                process.kill()
                await process.wait()
        try:
            reply = json.loads(out)
        except ValueError:
            said = (err or out).decode(errors="replace").strip()
            if b"usage: pairmux mcp" in out:
                raise PairmuxError(_TOO_OLD, "E_BAD_ARGS") from None
            raise PairmuxError(f"pairmux gave no reply: {said[-300:]}") from None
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


def own_environment(names: Iterable[str] = ()) -> dict[str, str]:
    """What KT gives a program of the user, and the variables named here as well.

    Blocking: KT may look up the environment of the user's shell.
    """
    return _own_environment(
        {name: os.environ[name] for name in names if name in os.environ}
    )


def _serves(server: Any) -> bool:
    """Whether a server of the creature is on and runs ``pairmux mcp serve``."""
    args = [str(arg) for arg in server.entry.get("args") or ()]
    return bool(server.enabled and server.entry.get("command")) and any(
        args[at : at + 2] == ["mcp", "serve"] for at in range(len(args))
    )


def pairmux_of(agent: Any, server: str = "") -> tuple[str, Pairmux]:
    """The pairmux server of a creature, by name or the only one, and how to ask it.

    Blocking: KT may look up the environment of the user's shell.
    """
    servers = agent.mcp_servers()
    fitting = [name for name, one in servers.items() if _serves(one)]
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
    command = (os.path.expanduser(config.command), *config.args)
    return name, Pairmux(command, _own_environment(config.env))
