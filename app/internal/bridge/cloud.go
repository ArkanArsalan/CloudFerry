package bridge

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// Pickers are the native file dialogs; the Wails side provides them. A
// cancelled dialog gives an empty answer and no error.
type Pickers interface {
	Folder(title string) (string, error)
	Files(title string) ([]string, error)
}

// UsePickers gives the service its dialogs (a function, so Wails does not bind it).
func UsePickers(s *Service, p Pickers) { s.pickers = p }

// PickFolder asks the user for a folder; "" if cancelled.
func (s *Service) PickFolder(title string) (string, error) {
	if s.pickers == nil {
		return "", errors.New("no file dialog is available")
	}
	return s.pickers.Folder(title)
}

// PickFiles asks the user for files; empty if cancelled.
func (s *Service) PickFiles(title string) ([]string, error) {
	if s.pickers == nil {
		return []string{}, errors.New("no file dialog is available")
	}
	l, err := s.pickers.Files(title)
	if l == nil {
		l = []string{}
	}
	return l, err
}

// CloudStartJob queues a transfer of the Cloud tab.
func (s *Service) CloudStartJob(pair string, req api.CloudJobRequest) (api.CloudJob, error) {
	return s.client.CloudStartJob(pair, req)
}

// CloudJobs lists the pair's transfers, oldest first.
func (s *Service) CloudJobs(pair string) ([]api.CloudJob, error) {
	l, err := s.client.CloudJobs(pair)
	if l == nil {
		l = []api.CloudJob{}
	}
	return l, err
}

// CloudCancelJob stops a transfer.
func (s *Service) CloudCancelJob(pair, id string) error { return s.client.CloudCancelJob(pair, id) }

// CloudMkdir makes a folder in the cloud.
func (s *Service) CloudMkdir(pair, path string) (api.CloudEntry, error) {
	return s.client.CloudMkdir(pair, path)
}

// CloudRename renames a cloud file or folder.
func (s *Service) CloudRename(pair, path, newName string) (api.CloudEntry, error) {
	return s.client.CloudRename(pair, path, newName)
}

// CloudMove moves cloud files and folders into destDir.
func (s *Service) CloudMove(pair string, paths []string, destDir, conflict string) (api.CloudMoveResult, error) {
	return s.client.CloudMove(pair, paths, destDir, conflict)
}

// CloudDeletePreview says what deleting paths would remove.
func (s *Service) CloudDeletePreview(pair string, paths []string) (api.CloudDeletePreview, error) {
	return s.client.CloudDeletePreview(pair, paths)
}

// CloudDelete deletes what the preview with this token showed.
func (s *Service) CloudDelete(pair, token string) (api.CloudDeleteResult, error) {
	return s.client.CloudDelete(pair, token)
}

// CloudEdits lists the opened copies of cloud files.
func (s *Service) CloudEdits(pair string) ([]api.CloudEdit, error) {
	l, err := s.client.CloudEdits(pair)
	if l == nil {
		l = []api.CloudEdit{}
	}
	return l, err
}

// CloudUploadEdit queues the upload of a changed copy.
func (s *Service) CloudUploadEdit(pair, id string) (api.CloudJob, error) {
	return s.client.CloudUploadEdit(pair, id)
}

// CloudDiscardEdit removes a copy and its changes.
func (s *Service) CloudDiscardEdit(pair, id string) error {
	return s.client.CloudDiscardEdit(pair, id)
}

// CloudOpen opens a file the daemon made for an "open" transfer, or one in the
// pair's local folder; no other path.
func (s *Service) CloudOpen(pair, localPath string) error {
	if s.underPair(pair, localPath) {
		return s.open(localPath)
	}
	jobs, err := s.client.CloudJobs(pair)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if j.Kind == api.JobOpen && slices.Contains(j.Results, localPath) {
			return s.open(localPath)
		}
	}
	edits, err := s.client.CloudEdits(pair) // jobs are forgotten at a restart, copies are not
	if err != nil {
		return err
	}
	if slices.ContainsFunc(edits, func(e api.CloudEdit) bool { return e.Local == localPath }) {
		return s.open(localPath)
	}
	return errors.New("that file cannot be opened from here")
}

// ShowLocal shows a file or folder of the pair's local folder in the file
// manager by opening the folder that holds it.
func (s *Service) ShowLocal(pair, localPath string) error {
	if !s.underPair(pair, localPath) {
		return errors.New("that is not in the synced folder on this computer")
	}
	if dir := filepath.Dir(localPath); s.underPair(pair, dir) {
		return s.open(dir)
	}
	return s.open(localPath) // the synced folder itself
}

// underPair reports whether p exists and, with symlinks resolved, lies in the
// pair's local folder.
func (s *Service) underPair(pair, p string) bool {
	pr, err := s.client.Pair(pair)
	if err != nil || !filepath.IsAbs(pr.Local) || !filepath.IsAbs(p) {
		return false
	}
	root, err1 := filepath.EvalSymlinks(pr.Local)
	real, err2 := filepath.EvalSymlinks(p)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(root, real)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
