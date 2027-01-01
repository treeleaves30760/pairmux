"""Any coding agent with a terminal UI, as a creature of a team.

The agent runs in a pairmux terminal and keeps its own model, tools, sign-in and way to
ask before it does something. KT hands it the messages of the creature and gets its
answer. The terminal stays when KT ends, so a resumed session finds the same agent in the
middle of the same conversation, and the user can look at it or take over at any time.

pairmux hears from Claude Code, Codex and agy when a turn ends and what its last message
was. Every other agent is told to hand in its answer with ``pairmux report``.
"""

import asyncio
import re
import secrets
import shutil
from typing import Any, ClassVar

from kohakuterrarium.external import ExternalCreature
from kohakuterrarium.external.types import ExternalInput
from kohakuterrarium.utils.logging import get_logger

from pairmux_terrarium.client import (
    REPORTS_FILES,
    Pairmux,
    PairmuxError,
    own_environment,
)
from pairmux_terrarium.options import AgentOptions, parse_options

logger = get_logger(__name__)

WAIT_SECONDS = 3600
# The screen of a program that has started and waits for input stands still this long.
_SETTLED_MS = 1500
_START_SECONDS = 60
_READY_SECONDS = 20
_GONE = frozenset({"E_DEAD", "E_NO_TERMINAL"})
# How long nobody has to answer a question before the turn goes on without.
_CARD_SECONDS = 600

_ANSWER = """\
[When you are done, hand in your answer. Nobody reads your screen, so this is the only way \
it arrives. Run this command once, as the last thing you do, with your whole answer in \
place of the dots:
{pairmux} report --file - <<'END_OF_ANSWER'
{token}
...
END_OF_ANSWER
Where the shell knows no <<, write the same lines to a file and run \
{pairmux} report --file FILE. Ask questions in the answer too.]"""


class AgentGone(PairmuxError):
    """The terminal of the agent has ended."""


class TurnStopped(Exception):
    """The user ended the turn at a question."""


class PairmuxAgent(ExternalCreature):
    """A creature whose loop is a coding agent in a pairmux terminal."""

    interfaces: ClassVar[frozenset[str]] = frozenset(
        {
            "converse",
            "system_prompt",
            "steer",
            "interrupt",
            "resume",
            "approvals",
            "activity",
        }
    )

    def __init__(self, config: Any, **kwargs: Any) -> None:
        self._options = AgentOptions()
        self._pairmux: Pairmux | None = None
        self._terminal = ""
        # Whether pairmux hears from the agent itself when a turn ends.
        self._reports = False
        # The agent has read the prompt of the creature in this conversation.
        self._introduced = False
        self._stop = asyncio.Event()
        # A message may stand in the agent, it has one, and it got another meanwhile.
        self._at_work = self._has_message = self._steered = False
        super().__init__(config, **kwargs)

    # ── the terminal ────────────────────────────────────────────

    async def open_harness(self) -> None:
        profile = self.llm_profile
        self._options = options = parse_options(
            getattr(profile, "extra_body", None) if profile is not None else None
        )
        env = await asyncio.to_thread(own_environment, options.pass_env)
        self._pairmux = Pairmux(
            (options.pairmux, "mcp", "serve", "--layer", options.layer), env
        )
        await self._pairmux.ask("ls")
        if (version := await self._pairmux.version()) and version < REPORTS_FILES:
            raise PairmuxError(
                "an agent as a creature needs pairmux 1.21.0 or newer: the user can "
                "run `pairmux update`"
            )

    async def close_harness(self) -> None:
        if self._terminal and not self._options.keep:
            await self._pairmux.ask("kill", self._terminal)
            self._terminal = ""

    def harness_state(self) -> dict[str, Any]:
        return {"terminal": self._terminal, "introduced": self._introduced}

    async def restore_harness(self, state: dict[str, Any]) -> None:
        name = str(state.get("terminal") or "")
        if not name:
            return
        row = await self._row(name)
        if row is None or row.get("status") == "dead":
            raise AgentGone(f"the terminal {self._path(name)} has ended")
        self._terminal, self._introduced = name, bool(state.get("introduced"))
        self._reports = _hooked(row)

    def _path(self, name: str = "") -> str:
        """The terminal as the user names it."""
        return f"{self._options.layer}/{name or self._terminal}"

    async def _row(self, name: str) -> dict[str, Any] | None:
        rows = (await self._pairmux.ask("ls")).get("terminals") or []
        return next((row for row in rows if row.get("name") == name), None)

    async def _open_terminal(self) -> None:
        """Start the agent and wait until it has drawn its screen."""
        slug = re.sub(r"[^a-z0-9_-]+", "-", self.config.name.lower()).strip("-_")
        folder = str(getattr(self.executor, "_working_dir", "") or ".")
        # A name of its own for each conversation: the same creature may be in several.
        name = f"{slug[:24] or 'agent'}-{secrets.token_hex(3)}"
        args = ["new", "--name", name, "--cwd", folder, "--size", self._options.size]
        reply = await self._pairmux.ask(*args, "--", *self._options.program)
        self._terminal, self._introduced = name, False
        self._reports = _hooked(reply)
        async with asyncio.timeout(_START_SECONDS):
            while True:
                await self._ask("wait", name, "--stable", str(_SETTLED_MS))
                if await self._screen():
                    return

    async def _ask(self, *args: str, stdin: str | None = None) -> dict[str, Any]:
        """Ask pairmux something about the terminal, which may have ended."""
        try:
            reply = await self._pairmux.ask(*args, stdin=stdin)
        except PairmuxError as exc:
            if exc.code in _GONE:
                raise await self._gone() from exc
            raise
        if reply.get("status") == "dead":
            raise await self._gone()
        return reply

    async def _gone(self) -> AgentGone:
        """That the agent has ended, with its last words: they may say why."""
        try:
            reply = await self._pairmux.ask("peek", self._terminal)
        except PairmuxError:
            reply = {}
        words = str(reply.get("output") or "").strip()[-1000:]
        said = f"; its last words:\n{words}" if words else ""
        program = " ".join(self._options.program)
        return AgentGone(f"{program} in {self._path()} has ended{said}")

    async def _screen(self) -> str:
        reply = await self._ask("peek", self._terminal, "--screen")
        return str(reply.get("output") or "").strip()

    # ── a turn ──────────────────────────────────────────────────

    async def run_turn(self, inputs: list[ExternalInput]) -> None:
        self._stop.clear()
        self._at_work = self._has_message = self._steered = False
        call = {"id": secrets.token_hex(4), "name": "pairmux"}
        work = asyncio.create_task(self._work(inputs, call))
        stop = asyncio.create_task(self._stop.wait())
        try:
            await asyncio.wait({work, stop}, return_when=asyncio.FIRST_COMPLETED)
            if not work.done():
                await _ended(work)
                await self._press_stop()
                raise TurnStopped
            answer = work.result()
        except TurnStopped:
            await self._row_ends(call, "stopped")
            await self.host.end_turn("interrupted")
        except Exception as exc:
            await self._row_ends(call, error=str(exc) or type(exc).__name__)
            raise
        else:
            await self._row_ends(call, "answered")
            await self.host.emit_text(answer)
        finally:
            self._at_work = self._has_message = False
            await _ended(work, stop)

    async def _row_ends(self, call: dict, output: str = "", error: str = "") -> None:
        if call.get("shown"):
            kind = "tool_error" if error else "tool_done"
            await self.host.emit_activity(
                kind, {**call, "output": output, "error": error}
            )

    async def _work(self, inputs: list[ExternalInput], call: dict[str, Any]) -> str:
        """Hand the inputs to the agent and wait for its answer."""
        said = "\n\n".join(item.text for item in inputs)
        if self._terminal:
            try:
                return await self._exchange(said, call)
            except AgentGone:
                self._terminal = ""
                if self._has_message:
                    raise
                # It ended between two turns, with all that was said.
                self.host.begins_anew()
        await self._open_terminal()
        return await self._exchange(said, call)

    async def _exchange(self, said: str, call: dict[str, Any]) -> str:
        if not call.get("shown"):
            args = {"terminal": self._path(), "see it": self._attach()}
            await self.host.emit_activity("tool_start", {**call, "args": args})
            call["shown"] = True
        token = f"ANSWER-{secrets.token_hex(4)}"
        parts = [said]
        if not self._introduced and (prompt := self.host.system_prompt().strip()):
            parts.insert(0, prompt)
        if not self._reports:
            own = self._options.pairmux
            program = "pairmux" if self._pairmux.finds("pairmux") else own
            parts.append(_ANSWER.format(pairmux=program, token=token))
            if self._introduced:
                # It hands in its answer a moment before it is ready for more.
                limit = ("--timeout", f"{_READY_SECONDS}s")
                await self._ask("wait", self._terminal, "--stable", "1000", *limit)
        await self._deliver("\n\n".join(parts))
        self._introduced = self._has_message = True
        if self._reports:
            return await self._last_message()
        return await self._handed_in(token)

    def _attach(self) -> str:
        return f"pairmux attach {self._path()}"

    async def _deliver(self, text: str) -> None:
        """Type the text into the agent, once it has room for a new turn."""
        while True:
            try:
                reply = await self._typed(text)
            except PairmuxError as exc:
                if exc.code != "E_BUSY":
                    raise
                # Somebody at the terminal gave it work, or it asks something.
                self._at_work = False
                await self._turn_ends()
                continue
            match reply.get("status"):
                case "delivered" | "sent":
                    return
                case "pending-approval":
                    # Typed by pairmux once the user has approved it there.
                    await self._user_looks(reply)
                    return
            # A dialog has the keyboard, such as "Do you trust this folder?".
            again = await self._card(
                f"{self.config.name} takes no message now",
                "Its terminal probably shows a question, such as whether it may work in "
                f"this folder. Answer it there, then send the message.\n\n{self._attach()}",
                [("again", "Send the message"), ("stop", "Stop")],
                default="stop",
            )
            if again != "again":
                raise PairmuxError(
                    f"{self.config.name} took no message: look at its terminal with "
                    f"`{self._attach()}`, answer what it asks, and send it again"
                )

    async def _typed(self, text: str, *more: str) -> dict[str, Any]:
        """Type one message. Once begun it is not broken off: half a message would
        stand in front of the next one."""
        args = ("tell", self._terminal, "--no-brief", *more, "--file", "-")
        self._at_work = True
        typing = asyncio.create_task(self._ask(*args, stdin=text))
        try:
            return await asyncio.shield(typing)
        except asyncio.CancelledError:
            await asyncio.wait({typing}, timeout=10)
            raise

    async def _turn_ends(self) -> dict[str, Any]:
        """Wait for the end of a turn; what the agent asks meanwhile goes to the user."""
        name, limit = self._terminal, f"{WAIT_SECONDS}s"
        while True:
            reply = await self._ask("wait", name, "--turn", "--timeout", limit)
            if reply.get("status") in ("blocked", "pending-approval"):
                await self._user_looks(reply)
            elif reply.get("status") != "timeout":
                return reply

    async def _last_message(self) -> str:
        """The last message of an agent that pairmux hears from."""
        answers: list[str] = []
        while True:
            reply = await self._turn_ends()
            said = str(reply.get("output") or "").strip()
            match reply.get("status"):
                case "turn-end":
                    answers.append(said)
                case "turn-failed":
                    raise PairmuxError(f"its turn failed: {said or 'no reason given'}")
                case _:
                    answers.append(self._seen(said or await self._screen()))
            if not await self._goes_on():
                return "\n\n".join(answer for answer in answers if answer)

    async def _goes_on(self) -> bool:
        """Whether a message that came during the turn has begun one of its own."""
        if not self._steered:
            return False
        self._steered = False
        await asyncio.sleep(1)
        row = await self._row(self._terminal)
        return ((row or {}).get("agent") or {}).get("state") in ("working", "blocked")

    async def _handed_in(self, token: str) -> str:
        """What an agent hands in with ``pairmux report``."""
        args = ["wait", self._terminal, "--note", "--timeout", f"{WAIT_SECONDS}s"]
        still = ["--stable", str(self._options.still_seconds * 1000)]
        while True:
            reply = await self._ask(*args, *still)
            if reply.get("status") == "stable":
                # It asks something, has forgotten the command, or works in silence.
                answer = await self._ask_about_silence(args, token)
                if answer is not None:
                    return answer
                still = []
            elif (answer := _answer_in(reply, token)) is not None:
                return answer

    async def _ask_about_silence(self, args: list[str], token: str) -> str | None:
        screen = await self._screen()
        seconds = self._options.still_seconds
        options = [
            ("wait", "Go on waiting"),
            ("screen", "Take its screen as the answer"),
            ("stop", "Stop"),
        ]
        asking = asyncio.create_task(
            self._card(
                f"{self.config.name} has been still for {seconds} seconds",
                "It may wait for a decision in its terminal. It has not handed in an "
                f"answer.\n\n{self._attach()}\n\n{screen[-1500:]}",
                options,
                default="screen",
            )
        )
        answering = asyncio.create_task(self._answered(args, token))
        try:
            await asyncio.wait({asking, answering}, return_when=asyncio.FIRST_COMPLETED)
            if answering.done():
                return answering.result()
            match asking.result():
                case "stop":
                    await self._press_stop()
                    raise TurnStopped
                case "screen":
                    return self._seen(await self._screen())
            return None
        finally:
            await _ended(asking, answering)

    async def _answered(self, args: list[str], token: str) -> str:
        while True:
            if (answer := _answer_in(await self._ask(*args), token)) is not None:
                return answer

    def _seen(self, screen: str) -> str:
        return (
            f"[{self.config.name} ended without an answer. This is on its screen:]\n"
            f"{screen}"
        )

    # ── the user ────────────────────────────────────────────────

    async def _user_looks(self, reply: dict[str, Any]) -> None:
        """Until the user has decided, in the terminal, what the agent asks there."""
        what = str(reply.get("output") or "").strip()
        if reply.get("status") == "pending-approval":
            where = f"pairmux approve {self._path()}"
        else:
            where = self._attach()
        asking = asyncio.create_task(
            self._card(
                f"{self.config.name} waits for your decision in its terminal",
                f"{what}\n\n{where}".strip(),
                [("wait", "I have answered there"), ("stop", "Stop")],
                default="wait",
                seconds=None,
            )
        )
        answered = asyncio.create_task(self._decided())
        try:
            await asyncio.wait({asking, answered}, return_when=asyncio.FIRST_COMPLETED)
            if not answered.done() and asking.result() == "stop":
                await self._press_stop()
                raise TurnStopped
            decision = await answered
        finally:
            await _ended(asking, answered)
        if decision.get("status") in ("denied", "withdrawn"):
            why = str(decision.get("output") or "no reason given")
            raise PairmuxError(f"the message was not allowed: {why}")

    async def _decided(self) -> dict[str, Any]:
        limit = f"{WAIT_SECONDS}s"
        args = ("wait", self._terminal, "--human", "--timeout", limit)
        while (reply := await self._ask(*args)).get("status") == "timeout":
            pass
        await asyncio.sleep(0.2)
        return reply

    async def _card(
        self,
        title: str,
        details: str,
        options: list[tuple[str, str]],
        *,
        default: str,
        seconds: float | None = _CARD_SECONDS,
    ) -> str:
        choices = [{"id": name, "label": label} for name, label in options]
        return await self.host.request_approval(
            title, details, choices, default=default, timeout_s=seconds
        )

    # ── during a turn ───────────────────────────────────────────

    async def steer(self, inputs: list[ExternalInput]) -> None:
        if not (self._reports and self._has_message):
            raise PairmuxError("it takes this with the next turn")
        row = await self._row(self._terminal)
        if ((row or {}).get("agent") or {}).get("state") != "working":
            raise PairmuxError("it takes this with the next turn")
        text = "\n\n".join(item.text for item in inputs)
        reply = await self._typed(text, "--steer")
        if reply.get("status") not in ("delivered", "sent"):
            raise PairmuxError("its terminal took no message")
        self._steered = True

    async def interrupt_turn(self) -> None:
        self._stop.set()

    async def _press_stop(self) -> None:
        """Press the keys with which the agent is interrupted."""
        if not self._at_work:
            return
        for key in self._options.interrupt_keys:
            await self._ask("send", self._terminal, "--key", key)
            await asyncio.sleep(0.15)


def _hooked(reply: dict[str, Any]) -> bool:
    return (reply.get("agent") or {}).get("hooks") == "active"


def _answer_in(reply: dict[str, Any], token: str) -> str | None:
    """The answer in a note; None for a note of somebody else, or of a turn before."""
    first, _, rest = str(reply.get("output") or "").strip().partition("\n")
    return rest.strip() if token in first else None


async def _ended(*tasks: asyncio.Task) -> None:
    for task in tasks:
        task.cancel()
    await asyncio.gather(*tasks, return_exceptions=True)


class AgentBackend:
    """What ``kt doctor`` asks. KT never builds a model from it."""

    @classmethod
    def doctor(cls) -> str:
        where = shutil.which("pairmux")
        if where is None:
            raise PairmuxError("the program pairmux was not found")
        return f"pairmux at {where}"


__all__ = ["AgentBackend", "PairmuxAgent"]
