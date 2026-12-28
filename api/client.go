package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to the daemon over its unix socket.
type Client struct{ SocketPath string }

func (c *Client) http() *http.Client { return c.httpTimeout(5 * time.Second) }

func (c *Client) httpTimeout(d time.Duration) *http.Client {
	return &http.Client{
		Timeout: d,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", c.SocketPath)
			},
		},
	}
}

// Do sends one request to an API path; a 2xx body is decoded into out (if not nil).
func (c *Client) Do(method, path string, out any) error { return c.doBody(method, path, nil, out) }

func dialError(err error) error {
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Op == "dial" {
		return ErrNoDaemon
	}
	return err
}

// apiError turns a non-2xx answer into an error.
func apiError(status int, body []byte) error {
	var e Error
	if json.Unmarshal(body, &e) != nil || e.Error.Code == "" {
		return fmt.Errorf("unexpected answer from the daemon: HTTP %d", status)
	}
	return &APIError{HTTPStatus: status, Code: e.Error.Code, Message: e.Error.Message}
}

// doBody is do with an optional JSON request body.
func (c *Client) doBody(method, path string, in, out any) error {
	return c.doBodyT(5*time.Second, method, path, in, out)
}

func (c *Client) doBodyT(timeout time.Duration, method, path string, in, out any) error {
	var rd io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://cloudferry"+path, rd)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpTimeout(timeout).Do(req)
	if err != nil {
		return dialError(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return apiError(resp.StatusCode, body)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("unreadable answer from the daemon: %w", err)
	}
	return nil
}

func pairPath(name, action string) string {
	p := "/v1/pairs/" + url.PathEscape(name)
	if action != "" {
		p += "/" + action
	}
	return p
}

// Health asks whether the daemon is up.
func (c *Client) Health() (Health, error) {
	var h Health
	err := c.Do("GET", "/v1/health", &h)
	return h, err
}

// Status returns the daemon and all pairs.
func (c *Client) Status() (Status, error) {
	var s Status
	err := c.Do("GET", "/v1/status", &s)
	return s, err
}

// Pair returns one pair.
func (c *Client) Pair(name string) (Pair, error) {
	var p Pair
	err := c.Do("GET", pairPath(name, ""), &p)
	return p, err
}

// AddPair adds a folder (first-run setup). It starts unlinked.
func (c *Client) AddPair(r AddPairRequest) (Pair, error) {
	var p Pair
	err := c.doBodyT(30*time.Second, "POST", "/v1/pairs", r, &p)
	return p, err
}

// LoginStart begins signing in to the cloud for a pair.
func (c *Client) LoginStart(name string, r LoginStartRequest) (LoginStep, error) {
	var st LoginStep
	err := c.doBodyT(2*time.Minute, "POST", pairPath(name, "login/start"), r, &st)
	return st, err
}

// LoginContinue answers the question of the previous login step.
func (c *Client) LoginContinue(name string, r LoginContinueRequest) (LoginStep, error) {
	var st LoginStep
	err := c.doBodyT(2*time.Minute, "POST", pairPath(name, "login/continue"), r, &st)
	return st, err
}

// SignOut removes the saved iCloud sign-in of a pair and pauses it (D-053).
// Nothing is deleted. It waits for a running sync, so it may take a while.
func (c *Client) SignOut(name string) (Pair, error) {
	var p Pair
	err := c.doBodyT(5*time.Minute, "POST", pairPath(name, "signout"), nil, &p)
	return p, err
}

// LoginCancel stops the pair's browser sign-in.
func (c *Client) LoginCancel(name string) (Pair, error) {
	var p Pair
	err := c.doBodyT(time.Minute, "POST", pairPath(name, "login/cancel"), nil, &p)
	return p, err
}

// SwitchProvider signs the pair out and makes it use another cloud. Nothing is deleted.
func (c *Client) SwitchProvider(name, provider string) (Pair, error) {
	var p Pair
	err := c.doBodyT(5*time.Minute, "POST", pairPath(name, "provider"), ProviderRequest{Provider: provider}, &p)
	return p, err
}

// SetProviderKey saves the user's own Google key for a Google Drive pair, or
// removes it (both empty). A change signs the pair out. Nothing is deleted.
func (c *Client) SetProviderKey(name, clientID, clientSecret string) (Pair, error) {
	var p Pair
	err := c.doBodyT(5*time.Minute, "PUT", pairPath(name, "provider-key"),
		ProviderKeyRequest{ClientID: clientID, ClientSecret: clientSecret}, &p)
	return p, err
}

// LinkPreview shows what the first link of an unlinked pair would do. Nothing
// is changed except the small marker file on both sides.
func (c *Client) LinkPreview(name string) (LinkPreview, error) {
	var pv LinkPreview
	err := c.doBodyT(10*time.Minute, "POST", pairPath(name, "link/preview"), nil, &pv)
	return pv, err
}

// LinkApply performs the first link of the preview with this token. It may
// take as long as the first upload and download: there is no time limit.
func (c *Client) LinkApply(name, token string) (Pair, error) {
	var p Pair
	err := c.doBodyT(0, "POST", pairPath(name, "link/apply"), LinkApplyRequest{Token: token}, &p)
	return p, err
}

func folderPath(name, folder, action string) string {
	return pairPath(name, "folders/"+url.PathEscape(folder)+"/"+action)
}

// Folders lists the top-level folders of a pair.
func (c *Client) Folders(name string) (FolderList, error) {
	var l FolderList
	err := c.doBodyT(2*time.Minute, "GET", pairPath(name, "folders"), nil, &l)
	return l, err
}

// FoldersEnable turns a pair into folder mode, leaving the folders in off switched off.
// It runs a sync first, so there is no time limit.
func (c *Client) FoldersEnable(name string, off []string) (FoldersEnableResult, error) {
	var r FoldersEnableResult
	if off == nil {
		off = []string{}
	}
	err := c.doBodyT(0, "POST", pairPath(name, "folders/enable"), FoldersEnableRequest{Off: off}, &r)
	return r, err
}

// FoldersDisable turns a folder-mode pair back into a whole pair; every folder
// that is off or new must be named in includeOff. It runs a sync first, so
// there is no time limit.
func (c *Client) FoldersDisable(name string, includeOff []string) (FoldersDisableResult, error) {
	var r FoldersDisableResult
	if includeOff == nil {
		includeOff = []string{}
	}
	err := c.doBodyT(0, "POST", pairPath(name, "folders/disable"), FoldersDisableRequest{IncludeOff: includeOff}, &r)
	return r, err
}

// FolderPreview shows what switching a folder on would do; like LinkPreview.
func (c *Client) FolderPreview(name, folder string) (LinkPreview, error) {
	var pv LinkPreview
	err := c.doBodyT(10*time.Minute, "POST", folderPath(name, folder, "preview"), nil, &pv)
	return pv, err
}

// FolderApply switches a folder on with the token of a preview that was shown.
func (c *Client) FolderApply(name, folder, token string) (Pair, error) {
	var p Pair
	err := c.doBodyT(0, "POST", folderPath(name, folder, "apply"), LinkApplyRequest{Token: token}, &p)
	return p, err
}

// FolderOff switches a folder off; the cloud is never touched.
func (c *Client) FolderOff(name, folder string, removeLocal bool) (FolderOffResult, error) {
	var r FolderOffResult
	err := c.doBodyT(2*time.Minute, "POST", folderPath(name, folder, "off"), FolderOffRequest{RemoveLocal: removeLocal}, &r)
	return r, err
}

// Sync asks for a sync of one pair now.
func (c *Client) Sync(name string) error { return c.Do("POST", pairPath(name, "sync"), nil) }

// SyncAll asks for a sync of every pair now.
func (c *Client) SyncAll() error { return c.Do("POST", "/v1/sync", nil) }

// Pause pauses a pair.
func (c *Client) Pause(name string) (Pair, error) {
	var p Pair
	err := c.Do("POST", pairPath(name, "pause"), &p)
	return p, err
}

// Resume resumes a pair.
func (c *Client) Resume(name string) (Pair, error) {
	var p Pair
	err := c.Do("POST", pairPath(name, "resume"), &p)
	return p, err
}

// ConfirmDeletes allows one forced sync after a delete-guard stop.
func (c *Client) ConfirmDeletes(name string) error {
	return c.Do("POST", pairPath(name, "confirm-deletes"), nil)
}

// History returns one page of past activity, newest first, and the Before
// value of the next page (0 when there is none).
func (c *Client) History(f HistoryFilter) ([]HistoryEntry, int64, error) {
	q := url.Values{}
	for k, v := range map[string]string{"pair": f.Pair, "kind": f.Kind, "q": f.Q} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if f.Before > 0 {
		q.Set("before", strconv.FormatInt(f.Before, 10))
	}
	if f.Limit > 0 {
		q.Set("limit", strconv.Itoa(f.Limit))
	}
	var page HistoryPage
	if err := c.Do("GET", "/v1/history?"+q.Encode(), &page); err != nil {
		return nil, 0, err
	}
	var next int64
	if page.NextBefore != nil {
		next = *page.NextBefore
	}
	return page.Entries, next, nil
}

// Conflicts lists the conflict copies that still exist (all pairs if pair is "").
func (c *Client) Conflicts(pair string) ([]Conflict, error) {
	var cs []Conflict
	err := c.Do("GET", "/v1/conflicts?pair="+url.QueryEscape(pair), &cs)
	return cs, err
}

// ResolveConflict resolves one conflict (keep: KeepOriginal, KeepCopy or
// KeepBoth). The daemon may wait for a running sync, so this call is allowed to
// take longer than the others.
func (c *Client) ResolveConflict(r ResolveRequest) error {
	return c.doBodyT(60*time.Second, "POST", "/v1/conflicts/resolve", r, nil)
}

// Config returns the effective configuration.
func (c *Client) Config() (Config, error) {
	var cfg Config
	err := c.Do("GET", "/v1/config", &cfg)
	return cfg, err
}

// Trash lists trash items (all pairs if pair is "").
func (c *Client) Trash(pair string) ([]TrashItem, error) {
	var items []TrashItem
	err := c.Do("GET", "/v1/trash?pair="+url.QueryEscape(pair), &items)
	return items, err
}

// RestoreTrash restores one trash item and returns where it went.
func (c *Client) RestoreTrash(pair, runID, path string) (string, error) {
	var res RestoreResult
	err := c.doBody("POST", "/v1/trash/restore", RestoreRequest{Pair: pair, RunID: runID, Path: path}, &res)
	return res.RestoredAs, err
}

// FileStatus asks for the state of up to MaxFileStatusPaths absolute paths; the answer is in the same order.
func (c *Client) FileStatus(paths []string) ([]FileState, error) {
	q := url.Values{"path": paths}
	var out []FileState
	err := c.Do("GET", "/v1/files/status?"+q.Encode(), &out)
	return out, err
}

// Events opens the event stream. since < 0 means "no replay": the stream
// starts with the current state of every pair and then goes live; since >= 0
// also replays the buffered events with a higher number. The channel is
// closed when ctx is done or the stream ends (for example the daemon stops, or
// this client was too slow and was dropped: reconnect with the last seq).
func (c *Client) Events(ctx context.Context, since int64) (<-chan Event, error) {
	path := "/v1/events"
	if since >= 0 {
		path += "?since=" + strconv.FormatInt(since, 10)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://cloudferry"+path, nil)
	if err != nil {
		return nil, err
	}
	hc := c.http()
	hc.Timeout = 0 // a stream has no overall time limit; ctx ends it
	resp, err := hc.Do(req)
	if err != nil {
		return nil, dialError(err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, apiError(resp.StatusCode, body)
	}
	ch := make(chan Event, 64)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 4<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" { // heartbeat
				continue
			}
			var ev Event
			if json.Unmarshal([]byte(line), &ev) != nil {
				continue
			}
			select {
			case ch <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

func homePath(name, folder, action string) string {
	return pairPath(name, "home-folders/"+url.PathEscape(folder)+"/"+action)
}

// HomeFolders lists the home folders that can be synced, with their state.
func (c *Client) HomeFolders(name string) (HomeFolderList, error) {
	var l HomeFolderList
	err := c.doBodyT(2*time.Minute, "GET", pairPath(name, "home-folders"), nil, &l)
	return l, err
}

// CloudList lists one level of the pair's iCloud Drive; path is relative to the
// root of the drive ("" = the root). Read-only.
func (c *Client) CloudList(pair, path string) (CloudListing, error) {
	var l CloudListing
	err := c.doBodyT(2*time.Minute, "GET", pairPath(pair, "cloud/list")+"?path="+url.QueryEscape(path), nil, &l)
	return l, err
}

// HomeFolderPreview shows what switching a home folder on would do; like LinkPreview.
func (c *Client) HomeFolderPreview(name, folder string) (LinkPreview, error) {
	var pv LinkPreview
	err := c.doBodyT(10*time.Minute, "POST", homePath(name, folder, "preview"), nil, &pv)
	return pv, err
}

// HomeFolderApply queues the first link of a home folder with the token of a
// preview that was shown and returns at once; the link runs in the daemon (see
// HomeFolders for its state and progress, HomeFolderCancel to stop it).
func (c *Client) HomeFolderApply(name, folder, token string) (Pair, error) {
	var p Pair
	err := c.doBodyT(2*time.Minute, "POST", homePath(name, folder, "apply"), LinkApplyRequest{Token: token}, &p)
	return p, err
}

// HomeFolderCancel drops a queued first link or stops the running one. Nothing is deleted.
func (c *Client) HomeFolderCancel(name, folder string) (Pair, error) {
	var p Pair
	err := c.doBodyT(2*time.Minute, "POST", homePath(name, folder, "cancel"), nil, &p)
	return p, err
}

// HomeFolderOff switches a home folder off; neither the cloud nor the home folder is touched.
func (c *Client) HomeFolderOff(name, folder string) (FolderOffResult, error) {
	var r FolderOffResult
	err := c.doBodyT(2*time.Minute, "POST", homePath(name, folder, "off"), nil, &r)
	return r, err
}

// HomeFilesPreview shows what syncing the files directly in the home folder
// would do (home mode, D-048); like LinkPreview.
func (c *Client) HomeFilesPreview(name string) (LinkPreview, error) {
	var pv LinkPreview
	err := c.doBodyT(10*time.Minute, "POST", pairPath(name, "home-files/preview"), nil, &pv)
	return pv, err
}

// HomeFilesApply queues the first link of the files directly in the home folder
// with the token of a preview that was shown; like HomeFolderApply it returns at once.
func (c *Client) HomeFilesApply(name, token string) (Pair, error) {
	var p Pair
	err := c.doBodyT(2*time.Minute, "POST", pairPath(name, "home-files/apply"), LinkApplyRequest{Token: token}, &p)
	return p, err
}

// HomeFilesCancel drops the queued first link of the files directly in the home folder or stops the running one.
func (c *Client) HomeFilesCancel(name string) (Pair, error) {
	var p Pair
	err := c.doBodyT(2*time.Minute, "POST", pairPath(name, "home-files/cancel"), nil, &p)
	return p, err
}

// HomeFilesOff stops syncing the files directly in the home folder; nothing is deleted.
func (c *Client) HomeFilesOff(name string) (FolderOffResult, error) {
	var r FolderOffResult
	err := c.doBodyT(2*time.Minute, "POST", pairPath(name, "home-files/off"), nil, &r)
	return r, err
}

// HomeFolderCheck queues the background check of a home folder (D-049); the
// result appears in HomeFolders as state "checked" with Check.Result.
func (c *Client) HomeFolderCheck(name, folder, mode string) (Pair, error) {
	var p Pair
	err := c.doBodyT(2*time.Minute, "POST", homePath(name, folder, "check"), CheckRequest{Mode: mode}, &p)
	return p, err
}

// HomeFilesCheck queues the background check of the files directly in the home folder (D-049).
func (c *Client) HomeFilesCheck(name, mode string) (Pair, error) {
	var p Pair
	err := c.doBodyT(2*time.Minute, "POST", pairPath(name, "home-files/check"), CheckRequest{Mode: mode}, &p)
	return p, err
}

// CloudFolderRename renames the pair's iCloud folder in the cloud (D-054). It
// is refused with ErrRenameUnsupported when the cloud cannot do it in one step.
func (c *Client) CloudFolderRename(name, newName string) (Pair, error) {
	var p Pair
	err := c.doBodyT(10*time.Minute, "POST", pairPath(name, "cloud-folder/rename"), CloudFolderRequest{Name: newName}, &p)
	return p, err
}

// CloudFolderSwitch makes the pair use another iCloud folder (D-054); the old one is left untouched.
func (c *Client) CloudFolderSwitch(name, newName string) (Pair, error) {
	var p Pair
	err := c.doBodyT(10*time.Minute, "POST", pairPath(name, "cloud-folder/switch"), CloudFolderRequest{Name: newName}, &p)
	return p, err
}
