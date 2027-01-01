"""Agents in pairmux terminals as creatures, in a real KohakuTerrarium.

The agents are imitations, built from test/fakeagent of this repository: one that pairmux
hears from, named claude, and one that it does not, named opencode.
"""

import asyncio
import contextlib
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path

import pytest
from kohakuterrarium.modules.output.event import UIReply
from kohakuterrarium.terrarium import Terrarium

from pairmux_terrarium.client import Pairmux

PAIRMUX = os.environ.get("PAIRMUX_BIN", "")
REPOSITORY = Path(__file__).resolve().parents[3]
pytestmark = pytest.mark.skipif(
    not PAIRMUX or not shutil.which("go"), reason="PAIRMUX_BIN is not set, or no Go"
)


@pytest.fixture(scope="session")
def agents():
    """A folder with the imitations, and pairmux under its own name."""
    folder = Path(tempfile.mkdtemp(prefix="ktp-", dir="/tmp"))
    for name in ("claude", "opencode"):
        command = ["go", "build", "-o", str(folder / name), "./test/fakeagent"]
        subprocess.run(command, cwd=REPOSITORY, check=True)
    (folder / "pairmux").symlink_to(Path(PAIRMUX).resolve())
    yield folder
    shutil.rmtree(folder, ignore_errors=True)


class Team:
    """A creature that is an agent, on an endpoint of its own."""

    def __init__(self, folder: Path, agents: Path) -> None:
        self.folder, self.short = folder, tempfile.mkdtemp(prefix="ktp-", dir="/tmp")
        self.session = str(folder / "one.kohakutr")
        self.env = {
            "PAIRMUX_STATE_DIR": f"{self.short}/s",
            "PAIRMUX_SOCKET": Path(self.short).name,
            "PAIRMUX_BACKEND": os.environ.get("PAIRMUX_BACKEND", "builtin"),
            "PAIRMUX_TMPDIR": self.short,
            "PAIRMUX_NOTIFY": "off",
            "PATH": f"{agents}:{os.environ['PATH']}",
        }
        self.cards: list = []

    def write(self, *program: str, **options) -> None:
        creature = self.folder / "helper"
        creature.mkdir(exist_ok=True)
        config = {
            "name": "helper",
            "system_prompt": "You are the helper of this team.",
            "controller": {
                "llm": "pairmux-agent/any",
                "extra_body": {"program": list(program), **options},
            },
        }
        (creature / "config.yaml").write_text(json.dumps(config))

    def pairmux(self, *args: str) -> dict:
        done = subprocess.run(
            [PAIRMUX, "--json", *args],
            env={**os.environ, **self.env},
            capture_output=True,
            text=True,
        )
        return json.loads(done.stdout)

    def at_a_terminal(self, *args: str) -> None:
        """Run a command that only a person may run, as one would."""
        import pty

        ours, theirs = pty.openpty()

        def read() -> None:
            # Linux ends a terminal that nobody writes to any more with an error.
            with contextlib.suppress(OSError):
                while os.read(ours, 4096):
                    pass

        reader = threading.Thread(target=read, daemon=True)
        reader.start()
        drop = ("PAIRMUX_SCOPE", "PAIRMUX_NAME", "PAIRMUX_OWNER_SOCKET", "CLAUDECODE")
        env = {k: v for k, v in os.environ.items() if k not in drop}
        try:
            subprocess.run(
                [PAIRMUX, *args],
                env={**env, **self.env},
                stdin=theirs,
                stdout=theirs,
                stderr=theirs,
                check=True,
                timeout=30,
            )
        finally:
            os.close(theirs)
            reader.join(5)
            os.close(ours)

    def terminals(self) -> list[str]:
        """The terminals of the layer that are alive, as the user names them."""
        rows = self.pairmux("ls", "--tree").get("terminals") or []
        names = []
        for row in rows:
            for one in [row, *(row.get("children") or [])]:
                name = one.get("path") or one["name"]
                if one.get("status") != "dead" and "helper-" in name:
                    names.append(f"kt/{name.rpartition('/')[2]}")
        return sorted(set(names))

    async def start(self) -> Terrarium:
        engine = Terrarium(pwd=str(self.folder))
        await engine.add_creature(
            str(self.folder / "helper"), session=self.session, io="headless"
        )
        self.listen(engine)
        return engine

    async def resume(self) -> Terrarium:
        engine = await Terrarium.resume(self.session, io="headless")
        self.listen(engine)
        return engine

    def listen(self, engine) -> None:
        router = agent_of(engine).output_router
        emit = router.emit

        async def heard(event):
            if event.type == "confirm":
                self.cards.append(event)
            return await emit(event)

        router.emit = heard

    def close(self) -> None:
        self.pairmux("kill", "kt")
        self.pairmux("kill", "--all", "--server")
        shutil.rmtree(self.short, ignore_errors=True)


@pytest.fixture
def team(tmp_path, agents, monkeypatch):
    made = Team(tmp_path, agents)
    for name, value in made.env.items():
        monkeypatch.setenv(name, value)
    yield made
    made.close()


def creature_of(engine):
    [creature] = engine.list_creatures()
    return creature


def agent_of(engine):
    return creature_of(engine).agent


async def say(engine, text: str) -> str:
    return (await asyncio.wait_for(creature_of(engine).run(text), 60)).text


async def eventually(true, seconds: float = 20):
    end = time.monotonic() + seconds
    while not (found := true()):
        assert time.monotonic() < end, "did not happen in time"
        await asyncio.sleep(0.05)
    return found


def press(engine, card, option: str) -> None:
    reply = UIReply(
        event_id=card.id, action_id=option, values={}, timestamp=time.time()
    )
    assert agent_of(engine).output_router.submit_reply(reply)


def session(team, steps):
    async def run():
        engine = await team.start()
        try:
            return await steps(engine)
        finally:
            await engine.shutdown()

    return asyncio.run(run())


@pytest.mark.parametrize("program", ["claude", "opencode"])
def test_answers_and_keeps_its_conversation(team, program):
    team.write(program)

    async def first(engine):
        assert "DONE: FINAL one" in await say(engine, "FINAL one")
        assert "DONE: FINAL two" in await say(engine, "FINAL two")

    session(team, first)
    [name] = team.terminals()
    screen = team.pairmux("peek", name, "--screen")["output"]
    assert screen.count("You are the helper of this team.") == 1

    async def second():
        engine = await team.resume()
        try:
            return await say(engine, "FINAL three")
        finally:
            await engine.shutdown()

    assert "DONE: FINAL three" in asyncio.run(second())
    assert team.terminals() == [name]
    screen = team.pairmux("peek", name, "--screen")["output"]
    assert screen.count("You are the helper of this team.") == 1


def test_a_long_answer_with_every_sign_arrives(team):
    team.write("opencode")
    odd = "FINAL `a` $HOME \"b\" 'c' \\n %s 訓練 " + "x" * 6000
    assert odd in session(team, lambda engine: say(engine, odd))


def test_begins_anew_when_its_terminal_is_gone(team):
    team.write("claude")

    async def steps(engine):
        await say(engine, "FINAL one")
        [name] = team.terminals()
        team.pairmux("kill", name)
        assert "DONE: FINAL two" in await say(engine, "FINAL two")
        [other] = team.terminals()
        assert other != name
        screen = team.pairmux("peek", other, "--screen")["output"]
        assert "You are the helper of this team." in screen

    session(team, steps)


def test_ends_its_terminal_when_told_so(team):
    team.write("claude", keep=False)
    session(team, lambda engine: say(engine, "FINAL one"))
    assert team.terminals() == []


def test_a_decision_is_left_to_the_user(team):
    team.write("claude")

    async def steps(engine):
        turn = asyncio.create_task(say(engine, "NEEDS-PERMISSION FINAL"))
        card = (await eventually(lambda: team.cards))[0]
        [name] = team.terminals()
        assert "make deploy" in card.payload["detail"]
        assert f"pairmux attach {name}" in card.payload["detail"]
        # Saying so in KT is no answer to the agent.
        press(engine, card, "wait")
        await asyncio.sleep(1)
        assert not turn.done() and len(team.cards) == 1
        team.pairmux("send", name, "--text", "y")
        assert "DONE: NEEDS-PERMISSION FINAL" in await turn

    session(team, steps)


def test_a_decision_in_the_terminal_closes_the_card(team):
    team.write("claude")

    async def steps(engine):
        turn = asyncio.create_task(say(engine, "NEEDS-PERMISSION FINAL"))
        card = (await eventually(lambda: team.cards))[0]
        team.pairmux("send", team.terminals()[0], "--text", "y")
        assert "DONE: NEEDS-PERMISSION FINAL" in await turn
        reply = UIReply(card.id, "wait", {}, time.time())
        assert not agent_of(engine).output_router.submit_reply(reply)

    session(team, steps)


def test_a_dialog_gets_no_message(team):
    team.write("claude", "--dialog")

    async def steps(engine):
        turn = asyncio.create_task(say(engine, "FINAL one"))
        card = (await eventually(lambda: team.cards))[0]
        [name] = team.terminals()
        screen = team.pairmux("peek", name, "--screen")["output"]
        assert "DIALOG-ACCEPTED" not in screen
        team.pairmux("send", name, "--key", "Enter")
        press(engine, card, "again")
        assert "DONE: FINAL one" in await turn

    session(team, steps)


def test_silence_goes_to_the_user(team):
    team.write("opencode", still_seconds=2)

    async def steps(engine):
        turn = asyncio.create_task(say(engine, "MUTE FINAL one"))
        card = (await eventually(lambda: team.cards))[0]
        press(engine, card, "screen")
        said = await turn
        assert "ended without an answer" in said and "DONE: MUTE FINAL one" in said
        assert "DONE: FINAL two" in await say(engine, "FINAL two")

    session(team, steps)


@pytest.mark.parametrize("program", ["claude", "opencode"])
def test_a_message_that_needs_approval(team, program, monkeypatch):
    team.write(program)
    with_policy(team, monkeypatch)

    async def steps(engine):
        await say(engine, "FINAL one")
        [name] = team.terminals()
        turn = asyncio.create_task(say(engine, "deploy FINAL two"))
        card = (await eventually(lambda: team.cards))[0]
        assert f"pairmux approve {name}" in card.payload["detail"]
        team.at_a_terminal("approve", name)
        assert "DONE: deploy FINAL two" in await turn
        turn = asyncio.create_task(say(engine, "deploy FINAL three"))
        await eventually(lambda: len(team.cards) == 2)
        team.at_a_terminal("deny", name, "not on a Friday")
        with pytest.raises(Exception, match="not on a Friday"):
            await turn
        assert "DONE: FINAL four" in await say(engine, "FINAL four")

    session(team, steps)


def test_the_user_stops_it(team):
    team.write("claude")

    async def steps(engine):
        turn = asyncio.create_task(say(engine, "NEEDS-PERMISSION FINAL"))
        card = (await eventually(lambda: team.cards))[0]
        press(engine, card, "stop")
        assert "DONE" not in await turn
        assert "DONE: FINAL two" in await say(engine, "FINAL two")

    session(team, steps)


def test_an_interrupt_ends_the_turn(team):
    team.write("claude")

    async def steps(engine):
        turn = asyncio.create_task(say(engine, "SLOW SLOW FINAL one"))
        await eventually(lambda: agent_of(engine)._has_message)
        began = time.monotonic()
        agent_of(engine).interrupt()
        await turn
        assert time.monotonic() - began < 1.2
        assert "DONE: FINAL two" in await say(engine, "FINAL two")

    session(team, steps)


def test_waits_for_work_that_somebody_gave_it(team):
    team.write("claude")

    async def steps(engine):
        await say(engine, "FINAL one")
        team.pairmux("tell", team.terminals()[0], "--no-brief", "SLOW mine")
        assert await say(engine, "FINAL two") == "DONE: FINAL two"

    session(team, steps)


_KILLED = """
import asyncio, os, signal, sys
sys.path.insert(0, sys.argv[1])
import test_agent as t
async def main():
    engine = t.Terrarium(pwd=sys.argv[2])
    await engine.add_creature(sys.argv[2] + "/helper", session=sys.argv[3], io="headless")
    first = asyncio.create_task(t.say(engine, sys.argv[4]))
    if "EARLY" in sys.argv[4]:
        await t.eventually(lambda: t.agent_of(engine)._terminal)
        await asyncio.sleep(0.3)
    elif "deploy" in sys.argv[4]:
        await t.eventually(lambda: t.agent_of(engine)._held)
        await asyncio.sleep(0.3)
    elif "SLOW" in sys.argv[4]:
        await t.eventually(lambda: t.agent_of(engine)._has_message)
        await asyncio.sleep(0.3)
    else:
        await first
    os.kill(os.getpid(), signal.SIGKILL)
asyncio.run(main())
"""


@pytest.mark.skipif(sys.platform == "win32", reason="no SIGKILL")
@pytest.mark.parametrize(
    "program, said",
    [
        ("opencode", "FINAL one"),
        ("claude", "SLOW SLOW FINAL one"),
        ("opencode", "EARLY FINAL one"),
        ("claude", "deploy FINAL one"),
    ],
)
def test_lasts_when_kt_is_killed(team, program, said, monkeypatch):
    with_policy(team, monkeypatch)
    team.write(program)
    here = str(Path(__file__).parent)
    child = subprocess.run(
        [sys.executable, "-c", _KILLED, here, str(team.folder), team.session, said],
        capture_output=True,
        text=True,
    )
    assert child.returncode == -signal.SIGKILL, child.stderr[-2000:]
    time.sleep(5)  # KT's watcher ends what its programs left behind
    [name] = team.terminals()

    async def run():
        engine = await team.resume()
        try:
            return await say(engine, "FINAL two")
        finally:
            await engine.shutdown()

    assert asyncio.run(run()) == "DONE: FINAL two"
    assert team.terminals() == [name]


def test_two_agents_work_as_a_team(team):
    """What one answers goes to the other, as the recipe has it."""
    team.write("claude")
    other = json.loads((team.folder / "helper" / "config.yaml").read_text())
    other["controller"]["extra_body"]["program"] = ["opencode"]
    (team.folder / "checker").mkdir()
    (team.folder / "checker" / "config.yaml").write_text(json.dumps(other))
    recipe = {
        "terrarium": {
            "name": "pair",
            "creatures": [
                {
                    "name": "helper",
                    "base_config": "./helper",
                    "output_wiring": ["helper-two"],
                },
                {"name": "helper-two", "base_config": "./checker"},
            ],
        }
    }
    (team.folder / "terrarium.yaml").write_text(json.dumps(recipe))

    async def run():
        engine = await Terrarium.from_recipe(
            str(team.folder / "terrarium.yaml"), pwd=str(team.folder), io="headless"
        )
        try:
            first = next(c for c in engine.list_creatures() if c.name == "helper")
            await asyncio.wait_for(first.run("FINAL one"), 60)
            await eventually(lambda: [n for n in team.terminals() if "helper-two" in n])
            [name] = [n for n in team.terminals() if "helper-two" in n]
            await eventually(
                lambda: "DONE: [output-wire from helper] DONE: FINAL one"
                in team.pairmux("peek", name, "--screen")["output"]
            )
        finally:
            await engine.shutdown()

    asyncio.run(run())


def test_a_message_during_the_turn_is_the_next_one(team):
    team.write("claude")

    async def steps(engine):
        creature = creature_of(engine)
        turn = asyncio.create_task(say(engine, "SLOW FINAL one"))
        await eventually(lambda: agent_of(engine)._has_message)
        await creature.inject_input("FINAL more", source="user")
        assert await turn == "DONE: SLOW FINAL one"
        await eventually(lambda: "DONE: FINAL more" in screen_of(team))

    session(team, steps)


def with_policy(team, monkeypatch):
    """The user wants to see every message that speaks of a deploy."""
    policy = team.folder / "policy"
    policy.write_text("ask \\bdeploy\\b\n")
    monkeypatch.setenv("PAIRMUX_POLICY", str(policy))


def screen_of(team) -> str:
    return team.pairmux("peek", team.terminals()[0], "--screen")["output"]


def test_an_approved_message_is_no_answer(team, monkeypatch):
    """The note of the approval quotes the message, with the word that an answer
    begins with."""
    team.write("opencode")
    with_policy(team, monkeypatch)

    async def steps(engine):
        await say(engine, "FINAL one")
        words = "SLOW deploy FINAL two, it was NOT submitted"
        turn = asyncio.create_task(say(engine, words))
        await eventually(lambda: team.cards)
        team.at_a_terminal("approve", team.terminals()[0])
        assert await turn == f"DONE: {words}"
        assert len(team.cards) == 1

    session(team, steps)


@pytest.mark.parametrize("how", ["card", "interrupt"])
def test_a_stopped_message_is_taken_back(team, monkeypatch, how):
    team.write("claude")
    with_policy(team, monkeypatch)

    async def steps(engine):
        await say(engine, "FINAL one")
        words = "deploy FINAL two, which was NOT submitted"
        turn = asyncio.create_task(say(engine, words))
        card = (await eventually(lambda: team.cards))[0]
        if how == "card":
            press(engine, card, "stop")
        else:
            agent_of(engine).interrupt()
        await turn
        rows = team.pairmux("ls", "--tree")["terminals"]
        assert "approval" not in json.dumps(rows)
        assert await say(engine, "FINAL three") == "DONE: FINAL three"
        assert len(team.cards) == 1
        assert "DONE: deploy FINAL two" not in screen_of(team)

    session(team, steps)


def test_a_held_message_ends_with_kt(team, monkeypatch):
    team.write("claude")
    with_policy(team, monkeypatch)

    async def steps(engine):
        await say(engine, "FINAL one")
        turn = asyncio.create_task(say(engine, "deploy FINAL two"))
        await eventually(lambda: team.cards)
        return turn

    session(team, steps)
    rows = team.pairmux("ls", "--tree")["terminals"]
    assert "approval" not in json.dumps(rows)


def test_an_agent_that_ends_in_a_turn_is_told_of(team):
    team.write("claude")

    async def steps(engine):
        told = []
        router = agent_of(engine).output_router
        notify = router.notify_activity

        def heard(kind, detail, *args, **more):
            told.append(str((more.get("metadata") or {}).get("note") or ""))
            return notify(kind, detail, *args, **more)

        router.notify_activity = heard
        await say(engine, "FINAL one")
        turn = asyncio.create_task(say(engine, "SLOW SLOW FINAL two"))
        await eventually(lambda: agent_of(engine)._has_message)
        team.pairmux("kill", team.terminals()[0])
        with pytest.raises(Exception, match="has ended"):
            await turn
        assert await say(engine, "FINAL three") == "DONE: FINAL three"
        assert len([note for note in told if "new" in note]) == 1

    session(team, steps)


def test_a_request_of_somebody_else_is_shown(team, monkeypatch):
    team.write("claude")
    with_policy(team, monkeypatch)

    async def steps(engine):
        await say(engine, "FINAL one")
        [name] = team.terminals()
        team.pairmux("tell", name, "--no-brief", "deploy FINAL mine")
        turn = asyncio.create_task(say(engine, "FINAL two"))
        card = (await eventually(lambda: team.cards))[0]
        assert "deploy FINAL mine" in card.payload["detail"]
        team.at_a_terminal("deny", name, "no")
        assert await turn == "DONE: FINAL two"

    session(team, steps)


def test_a_long_last_message_is_whole(team):
    team.write("claude")
    long = "FINAL " + "".join(f"{i:05d} " for i in range(8000)).strip()
    assert session(team, lambda engine: say(engine, long)) == f"DONE: {long}"


def test_notes_of_others_end_no_wait(team, monkeypatch):
    team.write("opencode", still_seconds=2)
    asked = []
    ask = Pairmux.ask

    async def counted(self, *args, **more):
        asked.append(args)
        return await ask(self, *args, **more)

    monkeypatch.setattr(Pairmux, "ask", counted)

    async def steps(engine):
        turn = asyncio.create_task(say(engine, "MUTE FINAL one"))
        await eventually(lambda: team.terminals() and "DONE: MUTE" in screen_of(team))
        [name] = team.terminals()
        team.pairmux("note", name, "I am looking at it")
        card = (await eventually(lambda: team.cards))[0]
        before = len(asked)
        await asyncio.sleep(2)
        assert len(asked) - before < 3 and len(team.cards) == 1
        token = re.search("ANSWER-[0-9a-f]{8}", screen_of(team)).group()
        team.pairmux("note", name, f"{token} All 12 pass\nand more")
        assert await turn == "All 12 pass\nand more"
        reply = UIReply(card.id, "screen", {}, time.time())
        assert not agent_of(engine).output_router.submit_reply(reply)

    session(team, steps)


def test_a_note_answers_no_question_of_the_agent(team):
    team.write("claude")

    async def steps(engine):
        turn = asyncio.create_task(say(engine, "NEEDS-PERMISSION FINAL"))
        await eventually(lambda: team.cards)
        [name] = team.terminals()
        team.pairmux("note", name, "I am looking at it")
        await asyncio.sleep(2)
        assert len(team.cards) == 1 and not turn.done()
        team.pairmux("send", name, "--text", "y")
        assert "DONE: NEEDS-PERMISSION FINAL" in await turn

    session(team, steps)


def test_a_new_prompt_reaches_it(team):
    team.write("claude")

    async def steps(engine):
        await say(engine, "FINAL one")
        agent_of(engine).update_system_prompt("NEW-RULES hold", replace=True)
        await say(engine, "FINAL two")
        await say(engine, "FINAL three")
        assert screen_of(team).count("NEW-RULES hold") == 1

    session(team, steps)


def test_a_stop_presses_nothing_into_a_dialog(team):
    team.write("claude", "--dialog", interrupt_keys=["Enter"])

    async def steps(engine):
        turn = asyncio.create_task(say(engine, "FINAL one"))
        await eventually(lambda: team.cards)
        agent_of(engine).interrupt()
        await turn
        await asyncio.sleep(0.5)
        assert "DIALOG-ACCEPTED" not in screen_of(team)

    session(team, steps)


@pytest.mark.parametrize("after", [0.1, 0.4, 1.5])
def test_a_stop_while_it_starts_leaves_no_second_agent(team, after):
    team.write("sh", "-c", "sleep 3; exec opencode")

    async def steps(engine):
        turn = asyncio.create_task(say(engine, "FINAL one"))
        await asyncio.sleep(after)
        agent_of(engine).interrupt()
        await turn
        assert await say(engine, "FINAL two") == "DONE: FINAL two"
        assert len(team.terminals()) == 1

    session(team, steps)


@pytest.mark.parametrize(
    "program, told",
    [
        ([], "names no agent"),
        (["sh", "-c", "echo no such model; exit 3"], "no such model"),
        (["no-such-agent"], "no-such-agent"),
    ],
)
def test_tells_why_it_does_not_start(team, program, told):
    team.write(*program)

    async def steps(engine):
        with pytest.raises(Exception, match=told):
            await say(engine, "FINAL one")

    session(team, steps)
