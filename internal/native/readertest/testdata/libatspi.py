"""Reads the window of TestLibatspi with the library that Orca is built on."""

import sys

import gi

gi.require_version("Atspi", "2.0")
from gi.repository import Atspi, GLib  # noqa: E402

told = []
Atspi.init()
listener = Atspi.EventListener.new(lambda e: told.append((e.type, e.source.get_name(), e.detail1, e.any_data)))
for kind in ("object:state-changed:focused", "object:text-changed", "object:text-caret-moved", "window:activate"):
    listener.register(kind)
loop = GLib.MainLoop()


def wait(what, found, seconds=10):
    """Runs the loop until found() gives something."""
    out = []

    def look():
        out[:] = [found()]
        if out[0]:
            loop.quit()
        return not out[0]

    GLib.timeout_add(20, look)
    late = GLib.timeout_add_seconds(seconds, loop.quit)
    loop.run()
    if not out[0]:
        sys.exit(f"waited in vain for {what}: {told}")
    GLib.source_remove(late)
    return out[0]


def window():
    desktop = Atspi.get_desktop(0)
    for i in range(desktop.get_child_count()):
        app = desktop.get_child_at_index(i)
        if app and app.get_child_count():
            assert app.get_role() == Atspi.Role.APPLICATION
            assert app.get_parent() == desktop
            return app.get_child_at_index(0)


def find(at, role, name):
    if at.get_role() == role and at.get_name() == name:
        return at
    for i in range(at.get_child_count()):
        found = find(at.get_child_at_index(i), role, name)
        if found:
            return found


frame = wait("the window", window)
assert frame.get_role() == Atspi.Role.FRAME, frame.get_role()
assert frame.get_state_set().contains(Atspi.StateType.ACTIVE)
field = find(frame, Atspi.Role.ENTRY, "Field")
states = field.get_state_set()
assert states.contains(Atspi.StateType.EDITABLE) and states.contains(Atspi.StateType.FOCUSED)
wait("the keyboard's place", lambda: ("object:state-changed:focused", "Field", 1, 0) in told)

assert Atspi.Text.get_character_count(field) == 6
line = Atspi.Text.get_string_at_offset(field, 0, Atspi.TextGranularity.LINE)
assert (line.content, line.start_offset, line.end_offset) == ("日本 abc", 0, 6), line.content
assert Atspi.Text.set_caret_offset(field, 2)
wait("the caret", lambda: [e for e in told if e[0] == "object:text-caret-moved" and e[2] == 2])
assert Atspi.Text.get_caret_offset(field) == 2
assert Atspi.Text.set_selection(field, 0, 3, 6)
assert (Atspi.Text.get_selection(field, 0).start_offset, Atspi.Text.get_n_selections(field)) == (3, 1)
assert Atspi.EditableText.insert_text(field, 0, "é", 2)
wait("the text", lambda: ("object:text-changed:insert", "Field", 0, "é") in told)
assert Atspi.Text.get_text(field, 0, -1) == "é日本 abc"
box = Atspi.Component.get_extents(field, Atspi.CoordType.WINDOW)
assert box.width == 300, box.width
print("libatspi reads it")
