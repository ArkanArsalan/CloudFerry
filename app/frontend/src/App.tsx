import { useEffect, useRef, useState } from "react";
import { api, Tab } from "./api";
import { useStore } from "./store";
import { Empty, Skeleton, TestBadge, Toasts } from "./ui";
import { Icon } from "./icons";
import Onboarding from "./Onboarding";
import Status from "./Status";
import Activity from "./Activity";
import Conflicts from "./Conflicts";
import Trash from "./Trash";
import Settings from "./Settings";
import Folders from "./Folders";
import DevSwitcher from "./DevSwitcher";
import Explorer from "./Explorer";
import { travel, useTabWake } from "./tabWake";
import { SignInDialog } from "./SignIn";
import { UpdateBanner, UpdateWindow } from "./Update";
import { CloudContext } from "./cloudContext";
import { cloudLabel, signInState } from "./cloud";

const TABS: { id: Tab; label: string; icon: string }[] = [
  { id: "status", label: "Status", icon: "home" },
  { id: "cloud", label: "Cloud", icon: "cloud" },
  { id: "activity", label: "Activity", icon: "list" },
  { id: "conflicts", label: "Conflicts", icon: "conflict" },
  { id: "trash", label: "Trash", icon: "trash" },
  { id: "settings", label: "Settings", icon: "gear" },
];

export default function App() {
  const store = useStore();
  const { up, loaded, pairs, conflicts, epoch } = store;
  // The command line (`--view conflicts --path /abs/file`) arrives in the URL query at first start
  // and as a navigate event when the app is already running.
  const query = new URLSearchParams(window.location.search);
  const mockStart = api.mode === "mock" ? api.dev!.start() : {};
  const [tab, setTab] = useState<Tab>(mockStart.tab ?? (query.get("view") === "conflicts" ? "conflicts" : "status"));
  const [focusPath, setFocusPath] = useState(query.get("path") ?? "");
  const [foldersOf, setFoldersOf] = useState<string | null>(null);
  // Which way the user travelled along the rail: the new page slides in from that side.
  const [dir, setDir] = useState<-1 | 0 | 1>(0);
  const go = (next: Tab) => { setDir(travel(TABS.map((t) => t.id), tab, next)); setTab(next); };
  const nav = useRef<HTMLElement>(null);
  useTabWake(nav, up === true ? tab : "");
  const [setup, setSetup] = useState<{ pair: string; legacy: boolean } | null>(null);
  const [setupDismissed, setSetupDismissed] = useState(false);
  // The tray's "Sign in again…" opens the window with ?view=signin (or a navigate event).
  const [wantSignIn, setWantSignIn] = useState(query.get("view") === "signin" || !!mockStart.signInDialog);

  // A mock state switch starts over: first screen of that state.
  useEffect(() => {
    if (epoch === 0) return;
    setTab(api.dev!.start().tab ?? "status");
    setSetup(null);
    setSetupDismissed(false);
    setFoldersOf(null);
    setWantSignIn(!!api.dev!.start().signInDialog);
  }, [epoch]);

  useEffect(() => {
    if (store.nav.n === 0) return;
    if (store.nav.view === "conflicts") { setTab("conflicts"); setFocusPath(store.nav.path); }
    if (store.nav.view === "signin") setWantSignIn(true);
  }, [store.nav]);

  const { openSignIn } = store;
  useEffect(() => {
    if (!wantSignIn || up !== true || !loaded) return;
    const p = pairs.find((x) => signInState(x) && x.can_sign_in);
    if (p) openSignIn(p.name);
    setWantSignIn(false);
  }, [wantSignIn, up, loaded, pairs, openSignIn]);

  // First run: nothing is set up yet, or a folder is not linked yet. Mock states can ask for a step.
  useEffect(() => {
    if (up !== true || !loaded || setup || setupDismissed) return;
    if (mockStart.step) setSetup({ pair: pairs[0]?.name ?? "", legacy: false });
    else if (pairs.length === 0) setSetup({ pair: "", legacy: false });
    else {
      const unlinked = pairs.find((p) => !p.linked);
      if (unlinked) setSetup({ pair: unlinked.name, legacy: !unlinked.home_mode });
    }
  }, [up, loaded, pairs, setup, setupDismissed, mockStart.step]);

  const closeSetup = () => { setSetup(null); setSetupDismissed(true); store.refresh(); };
  const cancelSetup = () => { setSetup(null); setSetupDismissed(true); };

  // A conflict that the file manager pointed at is highlighted.
  const match = focusPath === "" ? undefined : conflicts.find((c) => {
    const local = pairs.find((p) => p.name === c.pair)?.local.replace(/\/+$/, "");
    return local !== undefined && [c.path, c.copy].some((r) => `${local}/${r}` === focusPath);
  });
  const highlight = match ? `${match.pair}/${match.copy}` : "";

  const cloud = cloudLabel(store.home ?? pairs[0]);
  const signInPair = store.signIn ? pairs.find((p) => p.name === store.signIn!.pair) : undefined;
  const ready = up !== null && loaded && !(api.mode === "mock" && mockStart.loading && up !== false);
  const page = up === true && setup ? (
    <>
      <header className="appbar setup-rail">
        <div className="appbar-in"><span className="app-title"><Icon name="ferry" size={22} /> CloudFerry <TestBadge /></span></div>
      </header>
      <main className="wide">
        <Onboarding key={`${epoch}-${setup.pair}`} pair={setup.pair} info={pairs.find((p) => p.name === setup.pair)} legacy={setup.legacy} existing={pairs.map((p) => p.name)}
          onClose={closeSetup} onCancel={cancelSetup} refresh={store.refresh} mock={api.mode === "mock" && mockStart.step ? mockStart : undefined} />
      </main>
    </>
  ) : (
    <CloudContext.Provider value={cloud}>
      <header className="appbar">
        <div className="appbar-in">
          <span className="app-title"><Icon name="ferry" size={22} /> CloudFerry <TestBadge /></span>
          {up === true && (
            <nav className="tabs" aria-label="Sections" ref={nav}>
              {TABS.map((t) => (
                <button key={t.id} className={tab === t.id ? "tab on" : "tab"} aria-current={tab === t.id ? "page" : undefined}
                  onClick={() => { store.setError(""); store.setNotice(""); setFoldersOf(null); go(t.id); }}>
                  <Icon name={t.icon} size={16} /><span>{t.label}</span>
                  {t.id === "conflicts" && conflicts.length > 0 && <span className="badge" aria-label={`${conflicts.length} conflicts`}>{conflicts.length}</span>}
                </button>
              ))}
              <span className="tab-wake" aria-hidden="true" />
            </nav>
          )}
        </div>
      </header>
      <main data-travel={dir}>
        {up === false && (
          <section className="card down" aria-labelledby="down-h">
            <Empty icon="offline" title="CloudFerry is not running.">
              CloudFerry's background service is not running. It normally starts by itself when you log in. Try logging out and in again, or run <code>systemctl --user start cloudferry</code>. Your files are safe; this window updates by itself as soon as it starts.
            </Empty>
            <h2 id="down-h" className="sr-only">CloudFerry is not running</h2>
          </section>
        )}
        {up !== false && !ready && <><Skeleton rows={1} label="Loading" /><div className="card"><Skeleton rows={4} label="Loading folders" /></div></>}
        {up === true && ready && tab === "status" && !foldersOf && <UpdateBanner store={store} />}
        {up === true && ready && tab === "status" && (foldersOf
          ? <Folders key={foldersOf} pair={foldersOf} info={pairs.find((p) => p.name === foldersOf)} store={store} onClose={() => setFoldersOf(null)} />
          : <Status store={store} goto={go} openLegacyFolders={setFoldersOf} />)}
        {up === true && ready && tab === "cloud" && <Explorer store={store} />}
        {up === true && ready && tab === "activity" && <Activity key={epoch} store={store} />}
        {up === true && ready && tab === "conflicts" && <Conflicts store={store} highlight={highlight} />}
        {up === true && ready && tab === "trash" && <Trash key={epoch} store={store} />}
        {up === true && ready && tab === "settings" && <Settings store={store} />}
      </main>
      {store.signIn && signInPair && (
        <SignInDialog pair={signInPair} note={store.signIn.note} preset={mockStart.browser} onClose={store.closeSignIn}
          onSignedIn={() => { const after = store.signIn?.after; store.closeSignIn(); store.refresh(); after?.(); }} />
      )}
    </CloudContext.Provider>
  );
  // The toasts and the update window are not part of a page: they survive the change from setup to app.
  return (
    <>
      {page}
      <UpdateWindow store={store} />
      <Toasts items={store.toasts} onDismiss={store.dismissToast} />
      <DevSwitcher />
    </>
  );
}
