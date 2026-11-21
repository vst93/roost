#!/usr/bin/env python3
"""A freedesktop notification server, small enough to record what it is told.

`platform/notify` on Linux talks to `org.freedesktop.Notifications` when the app
has no desktop file — which `asuka build -p linux`'s binary does not install, so
this is the path a real window takes (modelled on
asuka@v0.2.12/platform/linux/src/notify.c: Notify, ActionInvoked,
NotificationClosed).

It owns the name, writes every Notify it receives as one JSON object per line to
`--out`, and taps the notification named in `<out>/tap` (that file is how the
probe presses one). Nothing here is a mock of roost: roost talks to it the way it
would talk to GNOME's notification server.
"""

import json
import os
import sys

from gi.repository import Gio, GLib

XML = """
<node>
  <interface name="org.freedesktop.Notifications">
    <method name="Notify">
      <arg type="s" direction="in"/>
      <arg type="u" direction="in"/>
      <arg type="s" direction="in"/>
      <arg type="s" direction="in"/>
      <arg type="s" direction="in"/>
      <arg type="as" direction="in"/>
      <arg type="a{sv}" direction="in"/>
      <arg type="i" direction="in"/>
      <arg type="u" direction="out"/>
    </method>
    <method name="CloseNotification"><arg type="u" direction="in"/></method>
    <method name="GetCapabilities"><arg type="as" direction="out"/></method>
    <method name="GetServerInformation">
      <arg type="s" direction="out"/>
      <arg type="s" direction="out"/>
      <arg type="s" direction="out"/>
      <arg type="s" direction="out"/>
    </method>
    <signal name="ActionInvoked"><arg type="u"/><arg type="s"/></signal>
    <signal name="NotificationClosed"><arg type="u"/><arg type="u"/></signal>
  </interface>
</node>
"""


class Server:
    def __init__(self, out):
        self.out = out
        self.path = out / "notify.jsonl"
        self.path.write_text("")
        self.next_id = 1
        self.by_id = {}
        self.ready = out / "ready"

    def call(self, conn, sender, path, iface, method, params, inv):
        if method in ("GetCapabilities",):
            inv.return_value(GLib.Variant("(as)", (["actions", "body"],)))
            return
        if method == "GetServerInformation":
            inv.return_value(GLib.Variant("(ssss)", ("stub", "roost probe", "1", "1.2")))
            return
        if method == "CloseNotification":
            (n,) = params.unpack()
            conn.emit_signal(None, "/org/freedesktop/Notifications",
                             "org.freedesktop.Notifications", "NotificationClosed",
                             GLib.Variant("(uu)", (n, 2)))
            inv.return_value(None)
            return
        # Notify(app_name, replaces_id, app_icon, summary, body, actions, hints, timeout)
        app_name, _replaces, icon, summary, body, actions, hints, _timeout = params.unpack()
        n = self.next_id
        self.next_id += 1
        self.by_id[n] = {"summary": summary, "body": body}
        record = {"id": n, "app": app_name, "icon": icon, "summary": summary,
                  "body": body, "actions": list(actions),
                  "hints": {k: hints[k] for k in hints}}
        with self.path.open("a") as f:
            f.write(json.dumps(record) + "\n")
        self.ready.write_text("1")
        inv.return_value(GLib.Variant("(u)", (n,)))

    def poll_tap(self, conn):
        tap = self.out / "tap"
        if not tap.exists():
            return True
        text = tap.read_text().strip()
        tap.unlink()
        if not text:
            return True
        n = int(text)
        conn.emit_signal(None, "/org/freedesktop/Notifications",
                         "org.freedesktop.Notifications", "ActionInvoked",
                         GLib.Variant("(us)", (n, "default")))
        return True


def main():
    out = None
    for i, arg in enumerate(sys.argv):
        if arg == "--out":
            out = sys.argv[i + 1]
    from pathlib import Path
    out = Path(out)
    out.mkdir(parents=True, exist_ok=True)
    server = Server(out)
    node = Gio.DBusNodeInfo.new_for_xml(XML)
    conn = Gio.bus_get_sync(Gio.BusType.SESSION, None)
    conn.register_object("/org/freedesktop/Notifications", node.interfaces[0], server.call,
                         None, None)
    held = Gio.bus_own_name_on_connection(conn, "org.freedesktop.Notifications",
                                          Gio.BusNameOwnerFlags.NONE, None, None)
    (out / "bus").write_text(conn.get_unique_name().strip())
    GLib.timeout_add(200, server.poll_tap, conn)
    print("listening", flush=True)
    GLib.MainLoop().run()
    del held


if __name__ == "__main__":
    main()