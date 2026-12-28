package api

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Values of CloudEntry.Locked.
const (
	LockedCloudFolder  = "cloud_folder"  // the pair's cloud folder or one of its parents
	LockedSyncedFolder = "synced_folder" // a switched-on folder
	LockedMarker       = "marker"        // CloudFerry's own .cloudferry-* files
	LockedGoogleDoc    = "google_doc"    // a Google document: no file action at all
)

// Kinds and states of a CloudJob, and the values of "conflict".
const (
	JobOpen     = "open"
	JobDownload = "download"
	JobUpload   = "upload"
	JobCopy     = "copy"

	JobQueued    = "queued"
	JobRunning   = "running"
	JobDone      = "done"
	JobFailed    = "failed"
	JobCancelled = "cancelled"

	ConflictFail     = ""
	ConflictKeepBoth = "keep_both"
	ConflictSkip     = "skip"
)

// Values of CloudEdit.State.
const (
	EditUnchanged = "unchanged"
	EditModified  = "modified" // changed here, not uploaded
	EditConflict  = "conflict" // changed here and the cloud file changed too
)

// CloudPathsMax is the most paths one request may name.
const CloudPathsMax = 1000

// CloudJobRequest is the body of POST /v1/pairs/{name}/cloud/jobs.
type CloudJobRequest struct {
	Kind     string   `json:"kind"`
	Paths    []string `json:"paths"`
	Dest     string   `json:"dest"`
	Conflict string   `json:"conflict"`
}

// CloudJob is one transfer of the Cloud tab (FR-45). Results are the paths it
// made: local for open and download, cloud for upload and copy.
type CloudJob struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	State      string   `json:"state"`
	BytesDone  int64    `json:"bytes_done"`
	BytesTotal int64    `json:"bytes_total"`
	FilesDone  int      `json:"files_done"`
	FilesTotal int      `json:"files_total"`
	Current    string   `json:"current"`
	Error      string   `json:"error"`
	Results    []string `json:"results"`
}

// CloudEdit is an opened copy of a cloud file that CloudFerry tracks.
type CloudEdit struct {
	ID    string `json:"id"`
	Path  string `json:"path"`  // cloud path
	Local string `json:"local"` // the copy on this computer
	State string `json:"state"`
}

// CloudMkdirRequest is the body of POST .../cloud/mkdir.
type CloudMkdirRequest struct {
	Path string `json:"path"`
}

// CloudRenameRequest is the body of POST .../cloud/rename.
type CloudRenameRequest struct {
	Path    string `json:"path"`
	NewName string `json:"new_name"`
}

// CloudMoveRequest is the body of POST .../cloud/move.
type CloudMoveRequest struct {
	Paths    []string `json:"paths"`
	DestDir  string   `json:"dest_dir"`
	Conflict string   `json:"conflict"`
}

// CloudMoveResult is the answer of POST .../cloud/move.
type CloudMoveResult struct {
	Moved int `json:"moved"`
}

// CloudDeletePreviewRequest is the body of POST .../cloud/delete/preview.
type CloudDeletePreviewRequest struct {
	Paths []string `json:"paths"`
}

// CloudDeletePreview says what a delete would remove. Token confirms it, once.
type CloudDeletePreview struct {
	Files   int   `json:"files"`
	Folders int   `json:"folders"`
	Bytes   int64 `json:"bytes"`
	// LocalFiles are synced copies on this computer; the next sync moves them
	// to CloudFerry's trash.
	LocalFiles int    `json:"local_files"`
	Bin        string `json:"bin"`
	Token      string `json:"token"`
}

// CloudDeleteRequest is the body of POST .../cloud/delete.
type CloudDeleteRequest struct {
	Token string `json:"token"`
}

// CloudDeleteResult counts the selected entries that were deleted.
type CloudDeleteResult struct {
	Deleted int `json:"deleted"`
}

// CheckCloudName checks the name of one new file or folder in the cloud. The
// error wraps ErrBadRequest.
func CheckCloudName(n string) error {
	bad := func(why string) error { return fmt.Errorf("%w: the name %q %s", ErrBadRequest, n, why) }
	switch {
	case n == "" || n == "." || n == "..":
		return bad("is not a file name")
	case len(n) > 255:
		return bad("is too long")
	case strings.Contains(n, "/"):
		return bad("has a slash")
	case strings.HasPrefix(strings.ToLower(n), ".cloudferry-"):
		return bad("is reserved for CloudFerry")
	}
	return CheckCloudPath("x/" + n)
}

// CloudStartJob queues a transfer.
func (c *Client) CloudStartJob(pair string, r CloudJobRequest) (CloudJob, error) {
	var j CloudJob
	err := c.doBodyT(2*time.Minute, "POST", pairPath(pair, "cloud/jobs"), r, &j)
	return j, err
}

// CloudJobs lists the pair's transfers, oldest first.
func (c *Client) CloudJobs(pair string) ([]CloudJob, error) {
	var l []CloudJob
	err := c.Do("GET", pairPath(pair, "cloud/jobs"), &l)
	return l, err
}

// CloudCancelJob stops or drops a transfer.
func (c *Client) CloudCancelJob(pair, id string) error {
	return c.Do("DELETE", pairPath(pair, "cloud/jobs/"+url.PathEscape(id)), nil)
}

func (c *Client) cloudPost(pair, action string, in, out any) error {
	return c.doBodyT(15*time.Minute, "POST", pairPath(pair, "cloud/"+action), in, out)
}

// CloudMkdir makes a folder in the cloud.
func (c *Client) CloudMkdir(pair, path string) (CloudEntry, error) {
	var e CloudEntry
	err := c.cloudPost(pair, "mkdir", CloudMkdirRequest{Path: path}, &e)
	return e, err
}

// CloudRename renames a cloud file or folder.
func (c *Client) CloudRename(pair, path, newName string) (CloudEntry, error) {
	var e CloudEntry
	err := c.cloudPost(pair, "rename", CloudRenameRequest{Path: path, NewName: newName}, &e)
	return e, err
}

// CloudMove moves cloud files and folders into destDir ("" = the top).
func (c *Client) CloudMove(pair string, paths []string, destDir, conflict string) (CloudMoveResult, error) {
	var r CloudMoveResult
	err := c.cloudPost(pair, "move", CloudMoveRequest{Paths: paths, DestDir: destDir, Conflict: conflict}, &r)
	return r, err
}

// CloudDeletePreview says what deleting paths would remove.
func (c *Client) CloudDeletePreview(pair string, paths []string) (CloudDeletePreview, error) {
	var p CloudDeletePreview
	err := c.cloudPost(pair, "delete/preview", CloudDeletePreviewRequest{Paths: paths}, &p)
	return p, err
}

// CloudDelete deletes what the preview with this token showed.
func (c *Client) CloudDelete(pair, token string) (CloudDeleteResult, error) {
	var r CloudDeleteResult
	err := c.cloudPost(pair, "delete", CloudDeleteRequest{Token: token}, &r)
	return r, err
}

// CloudEdits lists the opened copies.
func (c *Client) CloudEdits(pair string) ([]CloudEdit, error) {
	var l []CloudEdit
	err := c.doBodyT(2*time.Minute, "GET", pairPath(pair, "cloud/edits"), nil, &l)
	return l, err
}

// CloudUploadEdit queues the upload of a changed copy.
func (c *Client) CloudUploadEdit(pair, id string) (CloudJob, error) {
	var j CloudJob
	err := c.doBodyT(2*time.Minute, "POST", pairPath(pair, "cloud/edits/"+url.PathEscape(id)+"/upload"), nil, &j)
	return j, err
}

// CloudDiscardEdit removes a copy and its changes.
func (c *Client) CloudDiscardEdit(pair, id string) error {
	return c.Do("DELETE", pairPath(pair, "cloud/edits/"+url.PathEscape(id)), nil)
}
