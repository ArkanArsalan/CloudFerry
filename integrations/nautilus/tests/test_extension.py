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


repo.Nautilus = types.SimpleNamespace(
    InfoProvider=_Info, ColumnProvider=_ColP, Column=_Col,
    OperationResult=types.SimpleNamespace(COMPLETE="COMPLETE"))
repo.GObject = types.SimpleNamespace(GObject=_Obj)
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
