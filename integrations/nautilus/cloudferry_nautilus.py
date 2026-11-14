# Managed by CloudFerry. Changes are overwritten by "cloudferry integration install".
"""CloudFerry status emblems and column for Nautilus (nautilus-python, API 4.1).

Asks the CloudFerry daemon for per-file state (GET /v1/files/status) and
listens to GET /v1/events. It never blocks Nautilus: update_file_info and the
right-click menu answer from memory (file states, pair list), cache misses and
every action's HTTP call run on background threads. The only writes are the
user's menu actions (sync now, pause, resume). With no daemon it shows nothing
and costs nothing. Standard library only.
"""

import collections
import http.client
import json
import logging
import os
import re
import shutil
import socket
import subprocess
import threading
import time
import urllib.parse

import gi

gi.require_version("Nautilus", "4.1")
from gi.repository import Gio, GLib, GObject, Nautilus  # noqa: E402

log = logging.getLogger("cloudferry")

COLUMN_ATTR = "cloudferry_status"
BATCH_INTERVAL = 0.1  # seconds between batches of cache misses
BATCH_MAX = 1000  # API limit of paths per files/status call
REQUEST_TIMEOUT = 3.0
EVENT_READ_TIMEOUT = 40.0  # the daemon sends a heartbeat every 15 s
BACKOFF_MIN, BACKOFF_MAX = 1.0, 30.0
MAX_INFOS = 4096  # bounded memory of FileInfo objects
MAX_INFOS_PER_PATH = 4
HOMES_INTERVAL = 5.0  # seconds between reloads of the home folder lists
MAX_CACHE = 50000  # bounded memory of states; the oldest entries are dropped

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

# "notes.conflict1.txt": a copy the daemon made when both sides changed a file.
CONFLICT_COPY = re.compile(r"\.conflict\d+(\..*)?$")


def is_conflict_copy(path):
    return bool(CONFLICT_COPY.search(os.path.basename(path)))


def find_app():
    """The desktop app (cloudferry-app): next to the cloudferry binary, else on PATH, else None."""
    cli = shutil.which("cloudferry")
    if cli:
        cand = os.path.join(os.path.dirname(os.path.realpath(cli)), "cloudferry-app")
        if os.access(cand, os.X_OK) and os.path.isfile(cand):
            return cand
    return shutil.which("cloudferry-app")


def https_url(url):
    """True only for an https URL with a host (the pair's web_url comes from the daemon)."""
    if not isinstance(url, str):
        return False
    u = urllib.parse.urlparse(url)
    return u.scheme == "https" and bool(u.netloc)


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

    def __init__(self, sock_path, idle_add, app_path=None, open_uri=None, home=None):
        self.sock_path = sock_path
        self.home = home or os.path.expanduser("~")
        self.homes = {}  # pair name -> [absolute paths of its switched-on home folders]
        self.homes_dirty = threading.Event()  # set: reload the home folders in the background
        self.idle_add = idle_add
        self.app_path = app_path  # desktop app for "Show conflict versions", or None
        self.open_uri = open_uri  # callable(url), used on the main thread
        self.pairs = {}  # name -> Pair dict (from /v1/status and state events)
        self.lock = threading.Lock()
        self.cond = threading.Condition(self.lock)
        self.cache = {}  # path -> [state, fresh]; insertion order, capped at MAX_CACHE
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
        for fn in (self._batch_loop, self._events_loop, self._homes_loop):
            t = threading.Thread(target=fn, daemon=True, name="cloudferry-" + fn.__name__)
            t.start()
            self.threads.append(t)

    def stop(self):
        self.stop_flag.set()
        with self.cond:
            self.cond.notify_all()

    def _request(self, target, timeout=REQUEST_TIMEOUT, method="GET"):
        conn = _UnixConnection(self.sock_path, timeout)
        try:
            conn.request(method, target, headers={"Accept": "application/json"})
            resp = conn.getresponse()
            body = resp.read()
            if not 200 <= resp.status < 300:
                raise OSError("status %d" % resp.status)
            return json.loads(body) if body else None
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
                self.cache.pop(p, None)  # re-insert: the newest answer is the last
                self.cache[p] = [st, True]
                while len(self.cache) > MAX_CACHE:
                    del self.cache[next(iter(self.cache))]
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
                self.pairs = {}
                self.homes = {}
                self.pending.clear()
        self._invalidate_all()  # down: drops emblems; up: asks everything again

    def on_event(self, ev):
        seq = ev.get("seq")
        if isinstance(seq, int):
            self.last_seq = max(self.last_seq, seq)
        kind, data = ev.get("kind"), ev.get("data") or {}
        if kind == "state" and isinstance(data.get("name"), str):
            with self.lock:
                self.pairs[data["name"]] = data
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
        if kind == "state":
            self.homes_dirty.set()  # a home folder may have been switched on or off

    connected_at = 0.0

    def _homes_loop(self):
        """Keeps self.homes current. At most one reload per HOMES_INTERVAL; a
        failed call keeps the old list. Runs off the main thread."""
        while not self.stop_flag.is_set():
            if not self.homes_dirty.wait(1.0):
                continue
            self.homes_dirty.clear()
            if self.connected:
                self._load_homes()
            self.stop_flag.wait(HOMES_INTERVAL)

    def _load_homes(self):
        with self.lock:
            names = [n for n, p in self.pairs.items() if p.get("linked")]
        for name in names:
            try:
                l = self._request("/v1/pairs/%s/home-folders" % urllib.parse.quote(name, safe=""))
            except (OSError, ValueError, http.client.HTTPException):
                continue
            folders = l.get("folders") if isinstance(l, dict) else None
            paths = [os.path.join(self.home, f["name"]) for f in folders or []
                     if isinstance(f, dict) and f.get("state") == "on" and isinstance(f.get("name"), str)
                     and f["name"] and "/" not in f["name"] and not f["name"].startswith(".")]
            with self.lock:
                self.homes[name] = paths

    def _load_pairs(self):
        try:
            st = self._request("/v1/status")
        except (OSError, ValueError, http.client.HTTPException):
            return  # the state events fill the list in as they come
        pairs = st.get("pairs") if isinstance(st, dict) else None
        with self.lock:
            for p in pairs or []:
                if isinstance(p, dict) and isinstance(p.get("name"), str):
                    self.pairs[p["name"]] = p

    # ---- right-click menu: main thread, from memory only ----
    def _pair_of(self, path):
        best = None
        for p in self.pairs.values():
            roots = list(self.homes.get(p.get("name"), []))  # switched-on home folders
            local = p.get("local")
            if isinstance(local, str) and local:
                roots.append(local)
            for root in roots:
                root = root.rstrip("/") or "/"
                inside = path == root or path.startswith(root.rstrip("/") + "/")
                if inside and (best is None or len(root) > len(best[0])):
                    best = (root, p)
        return best[1] if best else None

    def plan(self, paths, background=False):
        """(pair, [(action, label)]) for the menu, or (None, []) outside pairs.
        Reads memory only; never touches the daemon."""
        if not paths:
            return None, []
        with self.lock:
            if not self.connected:
                return None, []
            pair, states = None, []
            for path in paths:
                p = self._pair_of(path)
                if p is None or (pair is not None and p.get("name") != pair.get("name")):
                    return None, []
                pair = p
                e = self.cache.get(path)
                st = e[0] if e else None
                if st in ("outside", "ignored"):
                    return None, []
                states.append(st)
        items = []
        if pair.get("linked"):
            items.append(("sync", "Sync now"))
        if https_url(pair.get("web_url")):
            items.append(("open", "Open in iCloud"))
        if background and pair.get("linked"):
            items.append(("resume", "Resume syncing") if pair.get("paused") else ("pause", "Pause syncing"))
        if (not background and len(paths) == 1 and self.app_path
                and (states[0] == "conflict" or is_conflict_copy(paths[0]))):
            items.append(("conflicts", "Show conflict versions"))
        return pair, items

    def perform(self, action, pair_name, web_url=None, path=None):
        """Run a menu action. Returns at once; errors are logged, never raised."""
        if action == "open":
            self._guard(self._open, web_url)  # no HTTP; launching is quick and wants the main thread
            return
        t = threading.Thread(target=self._guard, args=(self._act, action, pair_name, path),
                             daemon=True, name="cloudferry-action")
        t.start()
        self.threads.append(t)
        self.threads = [x for x in self.threads if x.is_alive()]

    @staticmethod
    def _guard(fn, *args):
        try:
            fn(*args)
        except Exception as e:  # never into Nautilus
            log.warning("cloudferry action failed: %s", e)

    def _open(self, url):
        if not https_url(url):
            raise ValueError("refusing to open a non-https address")
        if self.open_uri is None:
            raise RuntimeError("no way to open addresses")
        self.open_uri(url)

    def _act(self, action, pair_name, path=None):
        if action in ("sync", "pause", "resume"):
            name = urllib.parse.quote(pair_name, safe="")
            self._request("/v1/pairs/%s/%s" % (name, action), method="POST")
        elif action == "conflicts":
            if not self.app_path:
                raise RuntimeError("the desktop app is not installed")
            argv = [self.app_path, "--view", "conflicts"]
            if path and os.path.isabs(path):
                argv += ["--path", path]
            subprocess.Popen(argv, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                             stderr=subprocess.DEVNULL, start_new_session=True)
        else:
            raise ValueError("unknown action %r" % action)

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
                self._load_pairs()
                self.homes_dirty.set()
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


def _open_uri(url):
    Gio.AppInfo.launch_default_for_uri(url, None)


class CloudFerryExtension(GObject.GObject, Nautilus.InfoProvider, Nautilus.ColumnProvider,
                          Nautilus.MenuProvider):
    def __init__(self):
        super().__init__()
        self.core = Core(socket_path(), GLib.idle_add, find_app(), _open_uri)
        self.core.start()

    def update_file_info(self, file):
        try:
            emblem, text = self.core.lookup(file)
            if emblem:
                file.add_emblem(emblem)
            file.add_string_attribute(COLUMN_ATTR, text)
        except Exception as e:  # never into Nautilus
            log.warning("cloudferry file info failed: %s", e)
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

    # ---- right-click menu ----
    def _menu(self, paths, background):
        try:
            pair, items = self.core.plan(paths, background)
            if not items:
                return []
            top = Nautilus.MenuItem(name="CloudFerry::menu", label="CloudFerry")
            sub = Nautilus.Menu()
            top.set_submenu(sub)
            for action, label in items:
                it = Nautilus.MenuItem(name="CloudFerry::" + action, label=label)
                it.connect("activate", self._activate, action, pair.get("name", ""), pair.get("web_url"),
                           paths[0] if len(paths) == 1 and not background else None)
                sub.append_item(it)
            return [top]
        except Exception as e:  # a menu problem must never reach Nautilus
            log.warning("cloudferry menu failed: %s", e)
            return []

    def _activate(self, _item, action, pair_name, web_url, path=None):
        self.core.perform(action, pair_name, web_url, path)

    def get_file_items(self, files):
        try:
            paths = [uri_to_path(f.get_uri()) for f in files]
            if any(p is None for p in paths):
                return []
        except Exception as e:  # never into Nautilus
            log.warning("cloudferry menu failed: %s", e)
            return []
        return self._menu(paths, False)

    def get_background_items(self, folder):
        try:
            path = uri_to_path(folder.get_uri())
        except Exception as e:  # never into Nautilus
            log.warning("cloudferry menu failed: %s", e)
            return []
        return self._menu([path], True) if path else []
