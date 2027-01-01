// The update button (FR-48): the banner of the Status page, the update window and "Check for updates".
import { useEffect, useRef, useState } from "react";
import { api } from "./api";
import { Bar, Dialog, Spinner, errText } from "./ui";
import { Icon } from "./icons";
import type { Store } from "./store";
import {
  announceText, availableText, bannerKind, canCancel, checkProblem, checkResult, installedBannerText, installedHelp, mainAction,
  percent, resultKey, running, stillRunningText, updateSteps, versionText, windowTitle,
} from "./updateModel";
import type { Step, UpdateState } from "./updateModel";

/** "What's new" and "Open the download page" are the same release page. */
function openPage(failed: (message: string) => void) {
  api.openUpdatePage().catch((e) => failed(`The release page did not open: ${errText(e)}`));
}

export function UpdateBanner(props: { store: Store }) {
  const { store } = props;
  const { state, open, show, start } = store.updates;
  if (!state) return null;
  // The first setup has a page of its own, without this banner.
  const kind = bannerKind(state, { setup: false, windowOpen: open });
  if (!kind) return null;
  const failed = (message: string) => store.toast(message, "bad");

  if (kind === "updating") {
    return (
      <section id="update-banner" className="card update-banner busy" aria-labelledby="update-banner-h">
        <Spinner />
        <p id="update-banner-h">Updating to CloudFerry {versionText(state.version)}…</p>
        <div className="banner-actions">
          <button type="button" onClick={show}>Show</button>
        </div>
      </section>
    );
  }
  if (kind === "installed") {
    return (
      <section id="update-banner" className="card update-banner" aria-labelledby="update-banner-h">
        <Icon name="info" size={20} />
        <p id="update-banner-h">{installedBannerText()}</p>
        <div className="banner-actions">
          <button type="button" onClick={show}>Show</button>
        </div>
      </section>
    );
  }
  const manual = state.manual;
  return (
    <section id="update-banner" className="card update-banner" aria-labelledby="update-banner-h">
      <Icon name="download" size={20} />
      <p id="update-banner-h">{availableText(state)}</p>
      <div className="banner-actions">
        <button type="button" onClick={() => openPage(failed)}>What's new</button>
        {manual
          ? <button type="button" className="primary" onClick={() => openPage(failed)}><Icon name="external" size={16} /> Open the download page</button>
          : <button type="button" className="primary" onClick={start}>Update</button>}
      </div>
    </section>
  );
}

const STEP_STATE: Record<Step["state"], string> = { done: "Done: ", now: "In progress: ", todo: "Not started: " };

/** The steps as stops on a vertical route; the ferry waits at the current one. */
function Steps(props: { state: UpdateState; waited: boolean }) {
  const { state } = props;
  const pct = percent(state);
  return (
    <ol className="upsteps">
      {updateSteps(state, props.waited).map((s) => (
        <li key={s.id} className={`upstep ${s.state}`} aria-current={s.state === "now" ? "step" : undefined}>
          <span className="upmark" aria-hidden="true">
            {s.state === "done" ? <Icon name="check" size={14} /> : s.state === "now" ? <Icon name="ferry" size={16} /> : null}
          </span>
          <div className="upstep-text">
            <p>
              <span className="sr-only">{STEP_STATE[s.state]}</span>
              <span className="upstep-label">{s.label}</span>
              {s.hint && <span className="muted"> {s.hint}</span>}
            </p>
            {s.id === "download" && s.state === "now" && <Bar value={pct} label="Downloading the update" />}
            {s.id === "wait" && s.state === "now" && <button type="button" onClick={() => { api.updateNow().catch(() => {}); }}>Update now</button>}
          </div>
        </li>
      ))}
    </ol>
  );
}

function Window(props: { store: Store; state: UpdateState }) {
  const { store, state } = props;
  const { waited, error, starting, close, start } = store.updates;
  const { phase } = state;
  const [problem, setProblem] = useState("");
  const body = useRef<HTMLDivElement>(null);
  // Read while rendering: the dialog takes the focus before any effect of this component runs.
  const [opener] = useState(() => document.activeElement as HTMLElement | null);

  useEffect(() => () => {
    // After React removed the dialog. The button that opened it may be gone with the old state.
    requestAnimationFrame(() => {
      const back = opener?.isConnected && opener !== document.body
        ? opener
        : document.querySelector<HTMLElement>("#update-banner button:last-of-type, #check-updates");
      back?.focus();
    });
  }, [opener]);

  // To the text, not to a button: a second press of Enter must not skip the wait or cancel. Again
  // when the step takes the focused button away.
  const first = useRef(true);
  useEffect(() => {
    const dialog = body.current?.closest("dialog");
    const focused = document.activeElement;
    if (first.current || !dialog?.contains(focused) || focused === dialog) body.current?.focus();
    first.current = false;
    setProblem("");
  }, [phase]);

  // The status region is there, empty, before it has something to say. What the window shows when it
  // opens is read with the window (title and description); only later changes are spoken, so a
  // failure is not read twice.
  const announcement = announceText(state);
  const [said, setSaid] = useState("");
  const atOpen = useRef<string | null>(announcement);
  useEffect(() => {
    if (announcement === atOpen.current) return;
    atOpen.current = null;
    setSaid(announcement);
  }, [announcement]);

  const locked = phase === "installing" || phase === "restarting";
  const action = mainAction(state);
  const still = stillRunningText(state);
  const main = (
    <button type="button" className="primary" aria-disabled={starting || undefined}
      onClick={() => { if (action.kind === "page") openPage(setProblem); else if (!starting) start(); }}>
      {action.kind === "page" && <Icon name="external" size={16} />} {action.label}
    </button>
  );
  const shown = error || problem;

  return (
    <Dialog title={windowTitle(state)} onClose={locked ? () => {} : close} locked={locked} keepOnBackdrop
      describedBy={phase === "failed" || phase === "installed" ? "update-outcome" : undefined}>
      <div className="update-win" ref={body} tabIndex={-1}>
        <p className="sr-only" role="status">{said}</p>

        {running(phase) && (
          <>
            <Steps state={state} waited={waited} />
            <p className="muted">Your files are safe. Syncing continues after the restart.</p>
          </>
        )}

        {phase === "failed" && (
          <div id="update-outcome" className="update-outcome">
            {state.error && <p className="update-reason"><Icon name="alert" size={18} /><span>{state.error}</span></p>}
            {still && <p>{still}</p>}
          </div>
        )}

        {phase === "installed" && <p id="update-outcome">{installedHelp()}</p>}

        {shown && <p className="field-error" role="alert"><Icon name="alert" size={16} /> <span className="update-long">{shown}</span></p>}

        {canCancel(state) && (
          <div className="buttons">
            <button type="button" onClick={() => { api.cancelUpdate().catch((e) => setProblem(errText(e))); }}>Cancel</button>
          </div>
        )}
        {phase === "available" && (
          <div className="buttons">
            {main}
            <button type="button" onClick={() => openPage(setProblem)}>What's new</button>
            <button type="button" className="quiet" onClick={close}>Close</button>
          </div>
        )}
        {phase === "failed" && (
          <div className="buttons">
            {main}
            {action.kind === "update" && <button type="button" onClick={() => openPage(setProblem)}>Open the download page</button>}
            <button type="button" className="quiet" onClick={close}>Close</button>
          </div>
        )}
        {phase === "installed" && (
          <div className="buttons">
            <button type="button" className="primary" onClick={close}>Close</button>
          </div>
        )}
      </div>
    </Dialog>
  );
}

/** The update window. Outside every page: it stays while the daemon restarts and during the first setup. */
export function UpdateWindow(props: { store: Store }) {
  const { state, open } = props.store.updates;
  if (!state || !open || state.phase === "idle") return null;
  return <Window store={props.store} state={state} />;
}

/** Settings, About: the version and "Check for updates". */
export function VersionRow(props: { store: Store }) {
  const { store } = props;
  const { state, show } = store.updates;
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ kind: "newest" | "available" | "info" | "error"; text: string; about: string } | null>(null);
  const [problem, setProblem] = useState("");
  const key = resultKey(state);
  const latest = useRef(key);
  latest.current = key;
  // An answer goes when the state moves on; the change that the check itself causes keeps it.
  useEffect(() => {
    setResult((r) => (r && r.about !== key ? null : r));
    setProblem("");
  }, [key]);

  const check = async () => {
    if (busy) return;
    setBusy(true);
    setResult(null);
    setProblem("");
    try {
      const answer = await api.checkUpdate();
      const found = checkResult(answer);
      if (found) setResult({ ...found, about: resultKey(answer) });
      else show();
    } catch (e) {
      setResult({ ...checkProblem(errText(e)), about: latest.current });
    } finally {
      setBusy(false);
    }
  };

  const version = versionText(state?.current || store.version) || "unknown";
  return (
    <>
      <div className="setting version-row">
        <span>Version</span>
        <span className="value">
          <span className="version-figure">{version}</span>
          {/* aria-disabled, not disabled: the focus stays on the button while it asks. */}
          <button id="check-updates" type="button" aria-disabled={busy || undefined} onClick={check}>
            {busy ? <><Spinner /> Checking…</> : "Check for updates"}
          </button>
        </span>
      </div>
      <div className="check-result">
        {/* The status region holds the words only: the button next to them is not announced with them. */}
        {/* Never hidden: a status region has to exist before its text changes. */}
        <div className={!result ? undefined : result.kind === "error" ? "field-error" : result.kind === "available" ? "check-line has-action" : "check-line"}>
          {result && <Icon name={result.kind === "error" ? "alert" : result.kind === "info" ? "info" : result.kind === "newest" ? "check-circle" : "download"} size={16} />}
          <span role="status">{result?.text}</span>
          {result?.kind === "available" && (
            <button type="button" onClick={() => { if (state?.manual) openPage(setProblem); else show(); }}>
              {state?.manual ? <><Icon name="external" size={16} /> Open the download page</> : "Update"}
            </button>
          )}
        </div>
        {problem && <p className="field-error" role="alert"><Icon name="alert" size={16} /> <span>{problem}</span></p>}
      </div>
    </>
  );
}
