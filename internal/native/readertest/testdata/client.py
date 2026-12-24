"""Uses the client of atspi.sh with the keyboard, and hears what it tells."""

import subprocess
import sys
import time

import gi

gi.require_version("Atspi", "2.0")
from gi.repository import Atspi, GLib  # noqa: E402

heard = []
loop = GLib.MainLoop()


def hear(e):
    kind, x = e.type, e.source
    try:
        if kind.startswith("object:state-changed:focused"):
            if not e.detail1:
                return
            says = f"{x.get_role_name()}: {x.get_name()}: {x.get_description()}"
        elif kind.startswith("object:active-descendant-changed"):
            says = f"{e.any_data.get_role_name()}: {e.any_data.get_name()}"
        elif kind.startswith("object:text-caret-moved"):
            says = "line " + Atspi.Text.get_string_at_offset(x, e.detail1, Atspi.TextGranularity.LINE).content.strip()
        else:
            says = str(e.any_data)
    except GLib.GError:
        return  # it went before the question came
    heard.append((kind.split(":", 1)[1].rstrip(":"), says))
    print(f"  {heard[-1][0]:<30} {says[:120]}", flush=True)


def wait(kind, says, seconds=20):
    """Waits to hear something, and forgets all before it."""
    late = time.time() + seconds
    while time.time() < late:
        for i, (k, s) in enumerate(heard):
            if k.startswith(kind) and says in s:
                del heard[: i + 1]
                return
        GLib.timeout_add(20, loop.quit)
        loop.run()
    sys.exit(f"{kind} {says!r} was not told")


def press(*keys):
    print(" ".join(keys), flush=True)
    subprocess.run(["xdotool", "key", "--delay", "60", *keys], check=True)


Atspi.init()
listener = Atspi.EventListener.new(hear)
for kind in ("object:state-changed:focused", "object:text-changed", "object:text-caret-moved", "object:active-descendant-changed", "object:announcement", "window:activate"):
    listener.register(kind)

for _ in range(100):  # there is no window manager that would give it the keyboard
    window = subprocess.run(["xdotool", "search", "--name", "Klados"], capture_output=True, text=True).stdout.split()
    if window:
        break
    time.sleep(0.2)
subprocess.run(["xdotool", "windowfocus", window[0]], check=True)

wait("activate", "Klados")
wait("state-changed:focused", "list item: FAKE")
press("Return")
wait("state-changed:focused", "panel: Pods: ")
time.sleep(1)  # the list is told as it was at first
press("Down")
wait("state-changed:focused", "Status Running, Restarts 0")
press("ctrl+k")
wait("state-changed:focused", "entry: ")
press("d", "e", "p", "l", "o", "y")
wait("active-descendant-changed", "list item: Deployments")
press("Escape", "Return", "ctrl+e")
wait("state-changed:focused", "text: YAML of Pod")
press("Down")
wait("text-caret-moved", "line kind: Pod")
press("End", "colon", "space", "colon")
wait("text-changed:insert", ":")
wait("announcement", "Error: ")
press("BackSpace")
wait("text-changed:delete", ":")
