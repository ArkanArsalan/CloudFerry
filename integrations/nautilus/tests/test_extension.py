import json
import os
import shutil
import socket
import sys
import tempfile
import threading
import time
import types
import unittest
import urllib.parse

# Stub gi.repository before importing the extension (no Nautilus needed).
gi = types.ModuleType("gi")
gi.require_version = lambda *a: None
repo = types.ModuleType("gi.repository")


class _Col:
    def __init__(self, **kw):
        self.__dict__.update(kw)


class _Obj: pass
class _Info: pass
class _ColP: pass
class _MenuP: pass


class _Menu:
    def __init__(self):
        self.items = []

    def append_item(self, it):
        self.items.append(it)


class _MenuItem:
    def __init__(self, name="", label="", **kw):
        self.name, self.label, self.sub, self.cbs = name, label, None, []

    def set_submenu(self, m):
        self.sub = m

    def connect(self, sig, cb, *args):
        self.cbs.append((sig, cb, args))

    def activate(self):
        for _, cb, args in self.cbs:
            cb(self, *args)


repo.Nautilus = types.SimpleNamespace(
    InfoProvider=_Info, ColumnProvider=_ColP, Column=_Col, MenuProvider=_MenuP,
    Menu=_Menu, MenuItem=_MenuItem,
    OperationResult=types.SimpleNamespace(COMPLETE="COMPLETE"))
repo.GObject = types.SimpleNamespace(GObject=_Obj)
repo.Gio = types.SimpleNamespace(AppInfo=types.SimpleNamespace(launch_default_for_uri=lambda *a: True))
repo.GLib = types.SimpleNamespace(idle_add=lambda f, *a: f(*a))
gi.repository = repo
sys.modules.update({"gi": gi, "gi.repository": repo})
sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
import cloudferry_nautilus as cn  # noqa: E402

cn.BACKOFF_MIN = 0.05


class FakeInfo:
    def __init__(self, path):
        self.uri = "file://" + urllib.parse.quote(path)
        self.emblems, self.attrs, self.invalidated = [], {}, 0

    def get_uri(self):
        return self.uri

    def is_gone(self):
        return False

    def add_emblem(self, e):
        self.emblems.append(e)

    def add_string_attribute(self, k, v):
        self.attrs[k] = v

    def invalidate_extension_info(self):
        self.invalidated += 1


class FakeDaemon:
    """status: path -> state. stall: accept status calls and never answer."""

    def __init__(self, path):
        self.path, self.status, self.stall = path, {}, False
        self.homes = {}  # pair -> home-folders answer
        self.pairs, self.posts = [], []  # pairs for /v1/status; (method, target) of POSTs
        self.events = []  # connected event streams (sockets)
        self.srv = socket.socket(socket.AF_UNIX)
        self.srv.bind(path)
        self.srv.listen(8)
        self.held = []
        threading.Thread(target=self._accept, daemon=True).start()

    def _accept(self):
        while True:
            try:
                c, _ = self.srv.accept()
            except OSError:
                return
            threading.Thread(target=self._serve, args=(c,), daemon=True).start()

    def _serve(self, c):
        data = b""
        while b"\r\n\r\n" not in data:
            d = c.recv(4096)
            if not d:
                return
            data += d
        target = data.split(b" ")[1].decode()
        u = urllib.parse.urlparse(target)
        if u.path == "/v1/events":
            c.sendall(b"HTTP/1.1 200 OK\r\nContent-Type: application/x-ndjson\r\n"
                      b"Transfer-Encoding: chunked\r\n\r\n")
            self.send_line(c, {"seq": 1, "pair": "p", "kind": "state", "data": {}})
            self.events.append(c)
            return
        if self.stall:
            self.held.append(c)
            return
        if data.startswith(b"POST"):
            self.posts.append((threading.current_thread().name, u.path))
            c.sendall(b"HTTP/1.1 202 Accepted\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
            c.close()
            return
        if u.path.startswith("/v1/pairs/") and u.path.endswith("/home-folders"):
            body = json.dumps(self.homes.get(u.path.split("/")[3], {"folders": []})).encode()
            c.sendall(b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n"
                      b"Connection: close\r\n\r\n" % len(body) + body)
            c.close()
            return
        if u.path == "/v1/status":
            body = json.dumps({"pairs": self.pairs}).encode()
            c.sendall(b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n"
                      b"Connection: close\r\n\r\n" % len(body) + body)
            c.close()
            return
        paths = urllib.parse.parse_qs(u.query).get("path", [])
        body = json.dumps([{"path": p, "state": self.status.get(p, "outside")} for p in paths]).encode()
        c.sendall(b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n"
                  b"Connection: close\r\n\r\n" % len(body) + body)
        c.close()

    @staticmethod
    def send_line(c, ev):
        b = json.dumps(ev).encode() + b"\n"
        c.sendall(b"%x\r\n" % len(b) + b + b"\r\n")

    def emit(self, ev):
        for c in self.events:
            self.send_line(c, ev)

    def close(self):
        self.srv.close()
        for c in self.events + self.held:
            c.close()
        self.events = []


def wait_for(cond, timeout=3.0):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return True
        time.sleep(0.01)
    return cond()


class Base(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.sock = os.path.join(self.dir, "d.sock")
        self.daemon = FakeDaemon(self.sock)
        self.daemon.pairs = list(getattr(self, "daemon_pairs", []))
        self.ext = cn.CloudFerryExtension.__new__(cn.CloudFerryExtension)
        self.core = cn.Core(self.sock, repo.GLib.idle_add)
        self.ext.core = self.core
        self.core.start()
        self.assertTrue(wait_for(lambda: self.core.connected))

    def tearDown(self):
        self.core.stop()
        self.daemon.close()
        shutil.rmtree(self.dir, ignore_errors=True)

    def ask(self, path):
        info = FakeInfo(path)
        t0 = time.monotonic()
        res = self.ext.update_file_info(info)
        self.assertEqual(res, "COMPLETE")
        return info, time.monotonic() - t0


class TestExtension(Base):
    def test_stalled_daemon_never_blocks(self):
        self.daemon.stall = True
        for i in range(20):
            info, dt = self.ask("/home/u/CloudFerry/f%d" % i)
            self.assertLess(dt, 0.05)
            self.assertEqual(info.emblems, [])

    def test_cache_is_capped_and_errors_stay_inside(self):
        old = cn.MAX_CACHE
        cn.MAX_CACHE = 3
        try:
            self.daemon.status.update({"/s/%d" % i: "synced" for i in range(5)})
            self.core._fetch(["/s/%d" % i for i in range(5)])
            self.assertEqual(sorted(self.core.cache), ["/s/2", "/s/3", "/s/4"])
        finally:
            cn.MAX_CACHE = old
        self.ext.core = None  # any failure inside must not reach Nautilus
        self.assertEqual(self.ext.update_file_info(FakeInfo("/s/x")), "COMPLETE")
        self.assertEqual(self.ext.get_file_items([FakeInfo("/s/x")]), [])
        self.ext.core = self.core

    def test_miss_is_filled_and_invalidated(self):
        self.daemon.status["/s/a.txt"] = "synced"
        info, _ = self.ask("/s/a.txt")
        self.assertEqual(info.emblems, [])  # first answer is empty
        self.assertTrue(wait_for(lambda: info.invalidated == 1))
        info2, _ = self.ask("/s/a.txt")  # now a cache hit
        self.assertEqual(info2.emblems, ["emblem-cloudferry-synced"])
        self.assertEqual(info2.attrs[cn.COLUMN_ATTR], "Synced")

    def test_state_mapping_and_uri_rules(self):
        for st in ("synced", "syncing", "pending", "conflict", "error"):
            e, t = cn.view_for(st)
            self.assertEqual(e, "emblem-cloudferry-" + st)
            self.assertTrue(t)
        for st in ("outside", "ignored", "off", "bogus"):
            self.assertIsNone(cn.view_for(st)[0])
        self.assertEqual(cn.view_for("outside")[1], "")
        self.assertEqual(cn.view_for("off")[1], "Not synced on this computer")
        self.assertEqual(cn.uri_to_path("file:///a/b%20c"), "/a/b c")
        self.assertIsNone(cn.uri_to_path("file:///a/%ff"))  # not UTF-8
        self.assertIsNone(cn.uri_to_path("smb://h/a"))
        self.assertIsNone(cn.uri_to_path("file://other/a"))

    def test_files_event_invalidates_and_refreshes(self):
        self.daemon.status["/s/b"] = "pending"
        self.ask("/s/b")
        self.assertTrue(wait_for(lambda: self.core.cache.get("/s/b", [None, 0])[1]))
        info, _ = self.ask("/s/b")
        self.assertEqual(info.emblems, ["emblem-cloudferry-pending"])
        before = info.invalidated
        self.daemon.status["/s/b"] = "synced"
        self.daemon.emit({"seq": 2, "pair": "p", "kind": "files",
                          "data": {"pair": "p", "paths": ["/s/b"], "all": False}})
        self.assertTrue(wait_for(lambda: info.invalidated > before))
        # the invalidation made Nautilus ask again; the fresh answer then changes the view
        self.ask("/s/b")
        self.assertTrue(wait_for(lambda: self.core.cache["/s/b"] == ["synced", True]))
        self.assertTrue(wait_for(lambda: info.invalidated > before + 1))


PAIR = {"name": "p", "local": "/s", "linked": True, "paused": False,
        "web_url": "https://www.icloud.com/iclouddrive/"}


class TestMenu(Base):
    def setUp(self):
        cn.HOMES_INTERVAL = 0.05
        self.daemon_pairs = [dict(PAIR)]
        super().setUp()

    def _with_pairs(self, app="/bin/cloudferry-app"):
        self.core.app_path = app
        self.core.pairs = {"p": dict(PAIR)}

    def _seed(self, path, state):
        self.core.cache[path] = [state, True]

    def labels(self, paths, bg=False):
        return [l for _, l in self.core.plan(paths, bg)[1]]

    def test_only_inside_pairs(self):
        self._with_pairs()
        self._seed("/s/a", "synced")
        self._seed("/elsewhere/a", "outside")
        self._seed("/s/.tmp", "ignored")
        self.assertEqual(self.labels(["/s/a"]), ["Sync now", "Open in iCloud"])
        self.assertEqual(self.labels(["/elsewhere/a"]), [])
        self.assertEqual(self.labels(["/s/.tmp"]), [])
        self.assertEqual(self.labels(["/sx/a"]), [])  # prefix of the name is not inside
        self.assertEqual(self.labels(["/s"], True), ["Sync now", "Open in iCloud", "Pause syncing"])
        self.core.pairs["p"]["paused"] = True
        self.assertEqual(self.labels(["/s"], True)[-1], "Resume syncing")
        self.assertNotIn("Pause syncing", self.labels(["/s/a"]))  # background only
        self.core.pairs["p"]["web_url"] = "http://x/"
        self.assertNotIn("Open in iCloud", self.labels(["/s/a"]))  # https only
        self.assertEqual(self.ext._menu(["/elsewhere/a"], False), [])

    def test_menu_inside_switched_on_home_folders(self):
        self._with_pairs()
        self.core.home = "/h"
        self.daemon.homes["p"] = {"folders": [{"name": "Docs", "state": "on"}, {"name": "Pics", "state": "off"},
                                              {"name": "../x", "state": "on"}]}
        self.core.homes_dirty.set()
        self.assertTrue(wait_for(lambda: self.core.homes.get("p") == ["/h/Docs"]))
        self._seed("/h/Docs/a.txt", "synced")
        self.assertEqual(self.labels(["/h/Docs/a.txt"]), ["Sync now", "Open in iCloud"])
        self.assertEqual(self.labels(["/h/Docs"], True)[-1], "Pause syncing")
        self.assertEqual(self.labels(["/h/Pics/a.txt"]), [])  # switched off
        self.assertEqual(self.labels(["/h/Docsx/a"]), [])

    def test_conflict_item_needs_state_or_copy_and_app(self):
        self._with_pairs()
        self._seed("/s/a.txt", "conflict")
        self._seed("/s/a.conflict1.txt", "conflict")
        self._seed("/s/b.txt", "synced")
        self.assertIn("Show conflict versions", self.labels(["/s/a.txt"]))
        self.assertIn("Show conflict versions", self.labels(["/s/a.conflict1.txt"]))
        self.assertNotIn("Show conflict versions", self.labels(["/s/b.txt"]))
        self.assertNotIn("Show conflict versions", self.labels(["/s"], True))
        self.core.app_path = None
        self.assertNotIn("Show conflict versions", self.labels(["/s/a.txt"]))

    def test_conflict_action_starts_app_on_conflicts_view_with_path(self):
        launched = []
        orig = cn.subprocess.Popen
        cn.subprocess.Popen = lambda argv, **kw: launched.append(argv)
        try:
            self.core.app_path = "/bin/cloudferry-app"
            self.core._act("conflicts", "p", "/s/a.txt")
            self.core._act("conflicts", "p", "relative/a.txt")  # not absolute: no --path
            self.core._act("conflicts", "p")
        finally:
            cn.subprocess.Popen = orig
        self.assertEqual(launched, [
            ["/bin/cloudferry-app", "--view", "conflicts", "--path", "/s/a.txt"],
            ["/bin/cloudferry-app", "--view", "conflicts"],
            ["/bin/cloudferry-app", "--view", "conflicts"]])

    def test_menu_from_cache_with_stalled_daemon_and_action_off_thread(self):
        self.assertTrue(wait_for(lambda: "p" in self.core.pairs))  # loaded from /v1/status
        self._seed("/s/a", "synced")
        self.daemon.stall = True
        t0 = time.monotonic()
        top = self.ext._menu(["/s/a"], False)
        self.assertLess(time.monotonic() - t0, 0.05)
        self.assertEqual([i.label for i in top[0].sub.items], ["Sync now", "Open in iCloud"])
        t0 = time.monotonic()
        top[0].sub.items[0].activate()  # POST goes to a daemon that never answers
        self.assertLess(time.monotonic() - t0, 0.05)
        self.assertTrue(wait_for(lambda: self.daemon.held))  # the request is waiting off the main thread
        self.daemon.stall = False
        self.core.perform("pause", "p")
        self.assertTrue(wait_for(lambda: self.daemon.posts))
        name, target = self.daemon.posts[0]
        self.assertEqual(target, "/v1/pairs/p/pause")
        self.assertNotEqual(name, threading.main_thread().name)
        # a failing action is logged, not raised
        self.core.sock_path = "/nonexistent/x.sock"
        self.core.perform("sync", "p")
        opened = []
        self.core.open_uri = opened.append
        self.core.perform("open", "p", "file:///etc/passwd")
        self.assertEqual(opened, [])
        self.core.perform("open", "p", "https://www.icloud.com/iclouddrive/")
        self.assertEqual(opened, ["https://www.icloud.com/iclouddrive/"])


class TestDown(unittest.TestCase):
    def test_no_daemon_then_reconnect(self):
        d = tempfile.mkdtemp()
        sock = os.path.join(d, "d.sock")
        core = cn.Core(sock, repo.GLib.idle_add)
        ext = cn.CloudFerryExtension.__new__(cn.CloudFerryExtension)
        ext.core = core
        core.start()
        try:
            info = FakeInfo("/s/a")
            t0 = time.monotonic()
            ext.update_file_info(info)
            self.assertLess(time.monotonic() - t0, 0.05)
            self.assertEqual((info.emblems, info.attrs[cn.COLUMN_ATTR]), ([], ""))
            daemon = FakeDaemon(sock)
            daemon.status["/s/a"] = "conflict"
            self.assertTrue(wait_for(lambda: core.connected))
            self.assertTrue(wait_for(lambda: info.invalidated >= 1))  # asked again on connect
            ext.update_file_info(FakeInfo("/s/a"))
            self.assertTrue(wait_for(lambda: core.cache.get("/s/a", [0, 0])[1]))
            daemon.close()  # daemon goes away: cache cleared, emblems invalidated
            self.assertTrue(wait_for(lambda: not core.connected))
            self.assertEqual(core.cache, {})
            n = info.invalidated
            self.assertGreaterEqual(n, 2)
            fresh = FakeInfo("/s/a")
            ext.update_file_info(fresh)
            self.assertEqual(fresh.emblems, [])
        finally:
            core.stop()
            shutil.rmtree(d, ignore_errors=True)


if __name__ == "__main__":
    unittest.main()
