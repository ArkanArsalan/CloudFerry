"""CloudFerry status emblems and column for Nautilus (nautilus-python, API 4.1).

Read-only: this extension only asks the CloudFerry daemon for per-file state
(GET /v1/files/status) and listens to GET /v1/events. It never blocks
Nautilus: update_file_info answers from memory and queues misses for a
background thread. With no daemon it shows nothing and costs nothing.
Standard library only.
"""

import collections
import http.client
import json
import os
import socket
import threading
import time
import urllib.parse

import gi

gi.require_version("Nautilus", "4.1")
from gi.repository import GLib, GObject, Nautilus  # noqa: E402

COLUMN_ATTR = "cloudferry_status"
BATCH_INTERVAL = 0.1  # seconds between batches of cache misses
BATCH_MAX = 1000  # API limit of paths per files/status call
REQUEST_TIMEOUT = 3.0
EVENT_READ_TIMEOUT = 40.0  # the daemon sends a heartbeat every 15 s
BACKOFF_MIN, BACKOFF_MAX = 1.0, 30.0
MAX_INFOS = 4096  # bounded memory of FileInfo objects
MAX_INFOS_PER_PATH = 4

# state -> (emblem name or None, column text)
VIEWS = {
    "synced": ("emblem-cloudferry-synced", "Synced"),
    "syncing": ("emblem-cloudferry-syncing", "Syncing…"),
    "pending": ("emblem-cloudferry-pending", "Waiting to sync"),
    "conflict": ("emblem-cloudferry-conflict", "Conflict"),
    "error": ("emblem-cloudferry-error", "Error"),
    "off": (None, "Not synced on this computer"),
}
NO_VIEW = (None, "")


def view_for(state):
    """Emblem and text for a daemon state; unknown, outside and ignored show nothing."""
    return VIEWS.get(state, NO_VIEW)


def socket_path(env=None, home=None):
    """Same rule as the daemon (docs/API.md)."""
    env = os.environ if env is None else env
    home = home or os.path.expanduser("~")
    rt = env.get("XDG_RUNTIME_DIR", "")
    if os.path.isabs(rt):
        return os.path.join(rt, "cloudferry", "daemon.sock")
    sh = env.get("XDG_STATE_HOME", "")
    state = os.path.join(sh, "cloudferry") if os.path.isabs(sh) else os.path.join(home, ".local/state/cloudferry")
    return os.path.join(state, "run", "daemon.sock")


def uri_to_path(uri):
    """Absolute path for a file:// URI, or None (other scheme, remote host, non-UTF-8 name)."""
    if not uri or not uri.startswith("file://"):
        return None
    rest = uri[len("file://"):]
    if not rest.startswith("/"):
        host, _, tail = rest.partition("/")
        if host != "localhost":
            return None
        rest = "/" + tail
    try:
        return urllib.parse.unquote_to_bytes(rest).decode("utf-8")
    except UnicodeDecodeError:
        return None


class _UnixConnection(http.client.HTTPConnection):
    def __init__(self, path, timeout):
        super().__init__("localhost", timeout=timeout)
        self._path = path

    def connect(self):
        s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        s.settimeout(self.timeout)
        try:
            s.connect(self._path)
        except OSError:
            s.close()
            raise
        self.sock = s


class Core:
    """Cache, miss queue and the two background threads. No Nautilus types here
    except the FileInfo objects handed in."""

    def __init__(self, sock_path, idle_add):
        self.sock_path = sock_path
        self.idle_add = idle_add
        self.lock = threading.Lock()
        self.cond = threading.Condition(self.lock)
        self.cache = {}  # path -> [state, fresh]
        self.pending = set()
        self.infos = collections.OrderedDict()  # path -> [FileInfo]
        self.connected = False
        self.stop_flag = threading.Event()
        self.last_seq = 0
        self.threads = []

    # ---- called on the Nautilus main thread; must never block ----
    def lookup(self, info):
        """Returns the (emblem, text) to show now. Misses are queued."""
        path = uri_to_path(info.get_uri())
        if path is None:
            return NO_VIEW
        with self.lock:
            lst = self.infos.pop(path, [])
            if info not in lst:
                lst.append(info)
            self.infos[path] = lst[-MAX_INFOS_PER_PATH:]
            while len(self.infos) > MAX_INFOS:
                self.infos.popitem(last=False)
            entry = self.cache.get(path)
            if entry is None or not entry[1]:
                if self.connected:
                    self.pending.add(path)
                    self.cond.notify()
            return view_for(entry[0]) if entry else NO_VIEW

    # ---- background threads ----
    def start(self):
        for fn in (self._batch_loop, self._events_loop):
            t = threading.Thread(target=fn, daemon=True, name="cloudferry-" + fn.__name__)
            t.start()
            self.threads.append(t)

    def stop(self):
        self.stop_flag.set()
        with self.cond:
            self.cond.notify_all()

    def _request(self, target, timeout=REQUEST_TIMEOUT):
        conn = _UnixConnection(self.sock_path, timeout)
        try:
            conn.request("GET", target, headers={"Accept": "application/json"})
            resp = conn.getresponse()
            body = resp.read()
            if resp.status != 200:
                raise OSError("status %d" % resp.status)
            return json.loads(body)
        finally:
            conn.close()

    def _batch_loop(self):
        while not self.stop_flag.is_set():
            with self.cond:
                while not self.pending and not self.stop_flag.is_set():
                    self.cond.wait()
                if self.stop_flag.is_set():
                    return
            self.stop_flag.wait(BATCH_INTERVAL)  # let a burst of misses collect
            with self.lock:
                batch = [self.pending.pop() for _ in range(min(BATCH_MAX, len(self.pending)))]
            if batch:
                self._fetch(batch)

    def _fetch(self, paths):
        q = "&".join("path=" + urllib.parse.quote(p, safe="/") for p in paths)
        try:
            rows = self._request("/v1/files/status?" + q)
        except (OSError, ValueError, http.client.HTTPException):
            return  # unreachable or slow: show nothing; the events loop handles reconnect
        changed = []
        with self.lock:
            for row in rows if isinstance(rows, list) else []:
                p, st = row.get("path"), row.get("state")
                if not isinstance(p, str) or not isinstance(st, str):
                    continue
                old = self.cache.get(p)
                self.cache[p] = [st, True]
                if view_for(old[0] if old else None) != view_for(st):
                    changed.append(p)
        self._invalidate(changed)

    def _invalidate(self, paths):
        if not paths:
            return
        with self.lock:
            infos = [i for p in paths for i in self.infos.get(p, [])]
        if infos:
            self.idle_add(self._invalidate_now, infos)

    @staticmethod
    def _invalidate_now(infos):
        for i in infos:
            try:
                if not i.is_gone():
                    i.invalidate_extension_info()
            except Exception:
                pass
        return False  # run once

    def _invalidate_all(self):
        with self.lock:
            infos = [i for lst in self.infos.values() for i in lst]
        if infos:
            self.idle_add(self._invalidate_now, infos)

    def _set_connected(self, up):
        with self.lock:
            self.connected = up
            if not up:
                self.cache.clear()
                self.pending.clear()
        self._invalidate_all()  # down: drops emblems; up: asks everything again

    def on_event(self, ev):
        seq = ev.get("seq")
        if isinstance(seq, int):
            self.last_seq = max(self.last_seq, seq)
        kind, data = ev.get("kind"), ev.get("data") or {}
        if kind == "files":
            with self.lock:
                if data.get("all"):
                    for e in self.cache.values():
                        e[1] = False
                    drop = list(self.infos)
                else:
                    drop = [p for p in data.get("paths") or [] if isinstance(p, str)]
                    for p in drop:
                        if p in self.cache:
                            self.cache[p][1] = False
            # Stale entries keep showing until the fresh answer arrives (no flicker).
            self._invalidate(drop)
        elif kind == "state" and time.monotonic() - self.connected_at > 0.5:
            # (the first state events after connecting are just the initial snapshot)
            # syncing vs pending depends on the pair state, which has no path list.
            with self.lock:
                for e in self.cache.values():
                    e[1] = False
            self._invalidate_all()

    connected_at = 0.0

    def _events_loop(self):
        backoff = BACKOFF_MIN
        while not self.stop_flag.is_set():
            conn = None
            try:
                conn = _UnixConnection(self.sock_path, REQUEST_TIMEOUT)
                target = "/v1/events"
                if self.last_seq:
                    target += "?since=%d" % self.last_seq
                conn.request("GET", target)
                resp = conn.getresponse()
                if resp.status != 200:
                    raise OSError("status %d" % resp.status)
                conn.sock.settimeout(EVENT_READ_TIMEOUT)
                self.connected_at = time.monotonic()
                self._set_connected(True)
                backoff = BACKOFF_MIN
                while not self.stop_flag.is_set():
                    line = resp.readline()
                    if not line:
                        break  # daemon closed the stream
                    line = line.strip()
                    if not line:
                        continue  # heartbeat
                    try:
                        ev = json.loads(line)
                    except ValueError:
                        continue
                    if isinstance(ev, dict):
                        self.on_event(ev)
            except (OSError, http.client.HTTPException):
                pass
            finally:
                if conn is not None:
                    conn.close()
            self._set_connected(False)
            self.stop_flag.wait(backoff)
            backoff = min(backoff * 2, BACKOFF_MAX)


class CloudFerryExtension(GObject.GObject, Nautilus.InfoProvider, Nautilus.ColumnProvider):
    def __init__(self):
        super().__init__()
        self.core = Core(socket_path(), GLib.idle_add)
        self.core.start()

    def update_file_info(self, file):
        emblem, text = self.core.lookup(file)
        if emblem:
            file.add_emblem(emblem)
        file.add_string_attribute(COLUMN_ATTR, text)
        return Nautilus.OperationResult.COMPLETE

    def get_columns(self):
        return (
            Nautilus.Column(
                name="CloudFerry::status",
                attribute=COLUMN_ATTR,
                label="Sync status",
                description="Sync state of the file in CloudFerry",
            ),
        )
