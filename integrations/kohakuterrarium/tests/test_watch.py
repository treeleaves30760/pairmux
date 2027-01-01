"""The package in a real KohakuTerrarium with a real pairmux; only the model is a script.

Needs kohakuterrarium, pytest, and PAIRMUX_BIN: the pairmux to test. Every terminal is on
an endpoint of its own, never on the one you use.
"""

import asyncio
import json
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time
from pathlib import Path

import pytest

PACKAGE = Path(__file__).resolve().parents[1]
PAIRMUX = os.environ.get("PAIRMUX_BIN", "")
pytestmark = pytest.mark.skipif(not PAIRMUX, reason="PAIRMUX_BIN is not set")

# KT reads this when it is imported. A KT that a test starts has the same one: to another
# it would be a session from elsewhere, which it does not trust.
_HOME = os.environ.get("KTP_HOME") or tempfile.mkdtemp(prefix="ktp-", dir="/tmp")
os.environ["KTP_HOME"] = _HOME
os.environ["KT_CONFIG_DIR"] = f"{_HOME}/kt"

from kohakuterrarium.packages.install import install_package  # noqa: E402
from kohakuterrarium.terrarium import Terrarium  # noqa: E402
from kohakuterrarium.testing.llm import ScriptedLLM, ScriptEntry  # noqa: E402


@pytest.fixture(scope="session", autouse=True)
def installed():
    install_package(str(PACKAGE))
    yield
    shutil.rmtree(_HOME, ignore_errors=True)


class Listening(ScriptedLLM):
    """A scripted model that keeps what it was told last before each answer."""

    def __init__(self, script):
        super().__init__(script)
        self.heard: list[str] = []

    async def chat(self, messages, **options):
        last = messages[-1]
        said = last.get("content") if isinstance(last, dict) else last.content
        self.heard.append(said if isinstance(said, str) else json.dumps(said))
        async for piece in super().chat(messages, **options):
            yield piece


class Place:
    """One layer, opened by a person, and a creature that works in it."""

    def __init__(self, folder: Path) -> None:
        self.folder = folder
        self.short = tempfile.mkdtemp(prefix="ktp-", dir="/tmp")
        self.env = {
            "PAIRMUX_STATE_DIR": f"{self.short}/s",
            "PAIRMUX_SOCKET": Path(self.short).name,
            "PAIRMUX_BACKEND": os.environ.get("PAIRMUX_BACKEND", "builtin"),
            "PAIRMUX_TMPDIR": self.short,
            "PAIRMUX_NOTIFY": "off",
        }
        self.session = str(folder / "one.kohakutr")
        self.config = {
            "name": "trainer",
            "system_prompt": "You run jobs.",
            "tool_format": "native",
            "tools": [{"name": "pairmux_watch", "type": "package"}],
            "mcp_servers": [
                {
                    "name": "pairmux",
                    "command": PAIRMUX,
                    "args": ["mcp", "serve", "--layer", "trainer"],
                    "env": self.env,
                }
            ],
        }
        creature = folder / "trainer"
        creature.mkdir()
        self.creature = str(creature)
        self.write()

    def serve(self, *args: str) -> None:
        self.config["mcp_servers"][0]["args"] = ["mcp", "serve", *args]
        self.write()

    def write(self, **more) -> None:
        text = json.dumps({**self.config, **more})
        Path(self.creature, "config.yaml").write_text(text)

    def pairmux(self, *args: str) -> dict:
        env = {k: v for k, v in os.environ.items() if not k.startswith("PAIRMUX_")}
        done = subprocess.run(
            [PAIRMUX, "--json", *args],
            env={**env, **self.env},
            capture_output=True,
            text=True,
        )
        return json.loads(done.stdout)

    def job(self, command: str, name: str = "train") -> int:
        self.pairmux("new", "--name", "trainer/home")
        self.pairmux("new", "--name", f"trainer/{name}")
        reply = self.pairmux("run", f"trainer/{name}", command, "--timeout", "1s")
        assert reply["status"] == "running", reply
        return reply["cmd_id"]

    def until(self, file: str) -> str:
        return f"while [ ! -f {self.folder}/{file} ]; do sleep 0.1; done"

    def open(self, file: str) -> None:
        (self.folder / file).touch()

    async def start(self, llm, **options) -> Terrarium:
        engine = Terrarium(pwd=str(self.folder))
        await engine.add_creature(
            self.creature, llm=llm, session=self.session, io="headless", **options
        )
        return engine

    async def resume(self, llm) -> Terrarium:
        return await Terrarium.resume(self.session, llm=llm, io="headless")

    def close(self) -> None:
        self.pairmux("kill", "--all", "--server")
        for layer in ("trainer", "home"):
            self.pairmux("kill", layer)
        shutil.rmtree(self.short, ignore_errors=True)


@pytest.fixture
def place(tmp_path):
    made = Place(tmp_path)
    yield made
    made.close()


def watch(**args) -> ScriptEntry:
    return ScriptEntry(calls=[("pairmux_watch", {"terminal": "train", **args})])


def only(engine):
    [creature] = engine.list_creatures()
    return creature


def watches(engine) -> list[str]:
    agent = only(engine).agent
    return [one.trigger_id for one in agent.trigger_manager.list()]


async def eventually(true, seconds: float = 20) -> None:
    end = time.monotonic() + seconds
    while not true():
        assert time.monotonic() < end, "did not happen in time"
        await asyncio.sleep(0.05)


def test_wakes_once_when_the_command_ends(place):
    number = place.job(f"{place.until('go')}; echo Traceback; sh -c 'exit 3'")

    async def run():
        llm = Listening([watch(command_id=number, remind="save the log"), "ok", "saw it"])
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
            assert "Watching, id watch-pairmux-train-1" in llm.heard[1]
            assert watches(engine) == ["watch-pairmux-train-1"]
            place.open("go")
            await eventually(lambda: llm.call_count == 3)
            await eventually(lambda: not watches(engine))
        finally:
            await engine.shutdown()
        return llm.heard[2]

    said = asyncio.run(run())
    assert "has ended with exit code 3" in said and "Traceback" in said
    assert "Your note: save the log" in said


def test_tells_what_kt_missed_while_it_was_off(place):
    number = place.job(f"{place.until('go')}; echo 'loss=nan'; {place.until('end')}")

    async def first():
        llm = Listening([watch(command_id=number, pattern="loss=nan"), "ok"])
        engine = await place.start(llm)
        await only(engine).run("train")
        await engine.shutdown()

    async def second():
        llm = Listening([watch(command_id=number, pattern="loss=nan", after=after()), "ok", "over"])
        engine = await place.resume(llm)
        try:
            await eventually(lambda: llm.call_count >= 2)
            assert "printed a line that matches" in llm.heard[0]
            assert "Watching" in llm.heard[1]  # and not the same line again
            place.open("end")
            await eventually(lambda: llm.call_count == 3)
            assert "has ended with exit code 0" in llm.heard[2]
            await eventually(lambda: not watches(engine))
        finally:
            await engine.shutdown()

    def after() -> int:
        reply = place.pairmux(
            "wait", "trainer/train", "--done", "--cmd", str(number),
            "--pattern", "loss=nan", "--timeout", "5s",
        )
        return reply["after"]

    asyncio.run(first())
    place.open("go")
    time.sleep(1)
    asyncio.run(second())

    async def third():
        llm = Listening(["not asked"])
        engine = await place.resume(llm)
        try:
            await asyncio.sleep(2)
            assert watches(engine) == [] and llm.call_count == 0
        finally:
            await engine.shutdown()

    asyncio.run(third())


_KILLED = """
import asyncio, os, signal, sys
sys.path.insert(0, sys.argv[1])
import test_watch as t
async def main():
    engine = t.Terrarium(pwd=sys.argv[2])
    llm = t.ScriptedLLM([t.watch(command_id=int(sys.argv[4])), "ok"])
    await engine.add_creature(sys.argv[2] + "/trainer", llm=llm, session=sys.argv[3], io="headless")
    await t.only(engine).run("train")
    os.kill(os.getpid(), signal.SIGKILL)
asyncio.run(main())
"""


@pytest.mark.skipif(sys.platform == "win32", reason="no SIGKILL")
def test_lasts_when_kt_is_killed(place):
    number = place.job(f"{place.until('go')}; sh -c 'exit 9'")
    here = str(Path(__file__).parent)
    child = subprocess.run(
        [sys.executable, "-c", _KILLED, here, str(place.folder), place.session, str(number)],
        capture_output=True,
        text=True,
    )
    assert child.returncode == -signal.SIGKILL, child.stderr[-2000:]
    time.sleep(5)  # KT's watcher ends what its MCP server left behind
    place.open("go")

    async def run():
        llm = Listening(["I see"])
        engine = await place.resume(llm)
        try:
            await eventually(lambda: llm.call_count == 1)
        finally:
            await engine.shutdown()
        return llm.heard[0]

    assert "has ended with exit code 9" in asyncio.run(run())


def test_goes_still(place):
    number = place.job(f"echo working; {place.until('never')}")

    async def run():
        llm = Listening([watch(command_id=number, still_minutes=0.02), "ok", "hm"])
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
            await eventually(lambda: llm.call_count == 3)
        finally:
            await engine.shutdown()
        return llm.heard[2]

    assert "unchanged for 0.02 minutes" in asyncio.run(run())


def test_answers_at_once(place):
    number = place.job(f"echo 'loss=nan'; {place.until('never')}")
    outside = place.pairmux("new", "--name", "mine")
    assert outside["ok"]

    async def run():
        llm = Listening(
            [
                watch(command_id=number, pattern="loss=nan"),
                watch(command_id=99),
                watch(command_id=1, terminal="gone"),
                watch(command_id=1, terminal="mine"),
                watch(command_id=1, terminal="../mine"),
                watch(command_id=1, terminal="train,home"),
                watch(command_id=1, terminal="--all"),
                watch(command_id=number, pattern="("),
                watch(command_id=number, after=5),
                "done",
            ]
        )
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
            assert watches(engine) == []
        finally:
            await engine.shutdown()
        return llm.heard[1:]

    heard = asyncio.run(run())
    for said, part in zip(
        heard,
        [
            "No watch was set. Command 1 in the pairmux terminal 'train' printed",
            "no command 99",
            "gone",
            "no terminal",
            "is not a terminal",
            "is not a terminal",
            "is not a terminal",
            "bad --pattern",
            "after goes with pattern",
        ],
        strict=True,
    ):
        assert part in said


@pytest.mark.parametrize("args", [["-layer", "trainer"], ["--layer=trainer"]])
def test_other_ways_to_name_the_layer(place, args):
    place.pairmux("new", "--name", "mine")
    place.pairmux("run", "mine", "echo SECRET")
    place.job("echo own; sleep 60")
    place.serve(*args)

    async def run():
        llm = Listening([watch(terminal="mine", command_id=1), watch(command_id=1), "ok"])
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
        finally:
            await engine.shutdown()
        return llm.heard

    _, foreign, own, *_ = asyncio.run(run())
    assert "no terminal" in foreign and "SECRET" not in foreign
    assert "Watching" in own


def test_a_layer_under_the_terminal_of_somebody(place):
    place.pairmux("new", "--name", "theirs")
    place.pairmux("new", "--name", "theirs/other")
    place.pairmux("run", "theirs/other", "echo SECRET")
    place.serve("--layer", "theirs")
    place.write(plugins=[{"name": "pairmux_keep", "type": "package"}])
    new = {"server": "pairmux", "tool": "pairmux_new", "args": {"name": "x"}}

    async def run():
        llm = Listening(
            [
                watch(terminal="other", command_id=1),
                ScriptEntry(calls=[("mcp_call", new)]),
                "ok",
            ]
        )
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
        finally:
            await engine.shutdown()
        return llm.heard[1]

    said = asyncio.run(run())
    assert "SECRET" not in said and "theirs" in said
    paths = [one["path"] for one in place.pairmux("ls", "--tree")["terminals"]]
    assert sorted(paths) == ["theirs", "theirs/other"]


def test_watches_of_like_names(place):
    place.job("sleep 1", name="train-eval")
    place.job("sleep 600", name="train/eval")

    async def run():
        llm = Listening(
            [
                watch(terminal="train-eval", command_id=1),
                watch(terminal="train/eval", command_id=1),
                "ok",
                "first",
            ]
        )
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
            await eventually(lambda: llm.call_count >= 3)
            await eventually(lambda: "'train-eval' has ended" in " ".join(llm.heard))
            await eventually(lambda: watches(engine) == ["watch-pairmux-train.eval-1"])
        finally:
            await engine.shutdown()

    asyncio.run(run())


def test_says_when_the_terminal_is_gone(place):
    number = place.job(place.until("never"))

    async def run():
        llm = Listening([watch(command_id=number), "ok", "oh"])
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
            place.pairmux("kill", "trainer/train")
            await eventually(lambda: llm.call_count == 3)
            await eventually(lambda: not watches(engine))
        finally:
            await engine.shutdown()
        return llm.heard[2]

    said = asyncio.run(run())
    assert "is gone" in said or "no longer be watched" in said


def test_a_new_watch_takes_the_place_of_the_old_one(place):
    number = place.job(f"{place.until('go')}; echo over")

    async def run():
        script = [watch(command_id=number, remind="one"), watch(command_id=number, remind="two")]
        llm = Listening([*script, "ok", "fine"])
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
            assert len(watches(engine)) == 1
            place.open("go")
            await eventually(lambda: llm.call_count == 4)
            await asyncio.sleep(1)
            assert llm.call_count == 4
        finally:
            await engine.shutdown()
        return llm.heard[3]

    assert "Your note: two" in asyncio.run(run())


@pytest.mark.parametrize("name", ["train", "jobs/train", "other/train"])
@pytest.mark.parametrize("kept", [True, False])
def test_who_opens_the_layer_decides(place, kept, name):
    """The jobs of a creature end with KT, unless the plugin opened their layer."""
    place.write(plugins=[{"name": "pairmux_keep", "type": "package"}] if kept else [])
    # Not a program of the system: macOS hides the environment of those, and KT finds
    # what it has to end by a variable in it.
    job = f"{sys.executable} -c 'import time; time.sleep(600)'"

    def call(tool, **args):
        return ScriptEntry(
            calls=[("mcp_call", {"server": "pairmux", "tool": tool, "args": args})]
        )

    async def run():
        llm = Listening(
            [
                call("pairmux_new", name="other"),
                call("pairmux_new", name=name),
                call("pairmux_run", terminal=name, command=job, timeout="1s"),
                watch(terminal=name, command_id=1),
                "ok",
            ]
        )
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
        finally:
            await engine.shutdown()
        return llm.heard

    heard = asyncio.run(run())
    assert '"status":"running"' in heard[3].replace(" ", "").replace("\\", ""), heard
    assert "Watching" in heard[4]
    time.sleep(5)  # KT ends what is left behind a moment later
    reply = place.pairmux("peek", f"trainer/{name}")
    assert (reply.get("status") == "running") is kept, reply
    if kept:
        names = [one["name"] for one in place.pairmux("ls", "--tree")["terminals"]]
        assert len(names) == 3, names


@pytest.mark.parametrize("taken", [False, True])
def test_keep_without_a_layer(place, taken):
    if taken:  # by a layer: no terminal can have the name
        place.pairmux("new", "--name", "home/x")
    place.serve()
    place.write(plugins=[{"name": "pairmux_keep", "type": "package"}])

    async def run():
        new = {"server": "pairmux", "tool": "pairmux_new", "args": {"name": "train"}}
        llm = Listening([ScriptEntry(calls=[("mcp_call", new)]), "ok"])
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
        finally:
            await engine.shutdown()

    asyncio.run(run())
    time.sleep(5)  # KT ends what is left behind a moment later
    there = {one["name"]: one["status"] for one in place.pairmux("ls")["terminals"]}
    assert set(there) == {"home-2" if taken else "home", "train"}
    assert "dead" not in there.values()


def test_keep_two_at_once(place):
    """Two terminals opened in one turn: neither may open the layer for KT."""
    place.write(plugins=[{"name": "pairmux_keep", "type": "package"}])
    job = f"{sys.executable} -c 'import time; time.sleep(600)'"

    def both(tool, **args):
        return ScriptEntry(
            calls=[
                (
                    "mcp_call",
                    {
                        "server": "pairmux",
                        "tool": tool,
                        "args": {key: name, **args},
                    },
                )
                for name in ("a", "b")
                for key in ["name" if tool == "pairmux_new" else "terminal"]
            ]
        )

    async def run():
        llm = Listening(
            [both("pairmux_new"), both("pairmux_run", command=job, timeout="1s"), "ok"]
        )
        engine = await place.start(llm)
        try:
            await only(engine).run("train")
        finally:
            await engine.shutdown()

    asyncio.run(run())
    time.sleep(5)  # KT ends what is left behind a moment later
    for name in ("a", "b"):
        assert place.pairmux("peek", f"trainer/{name}").get("status") == "running"
