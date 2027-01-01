package main

import "github.com/wailsapp/wails/v3/pkg/application"

// pickers are the native file dialogs of the Cloud tab.
type pickers struct{ app *application.App }

func (p pickers) Folder(title string) (string, error) {
	defer leaveFolder()
	return p.app.Dialog.OpenFile().SetTitle(title).CanChooseDirectories(true).CanChooseFiles(false).
		CanCreateDirectories(true).PromptForSingleSelection()
}

func (p pickers) Files(title string) ([]string, error) {
	defer leaveFolder()
	return p.app.Dialog.OpenFile().SetTitle(title).CanChooseFiles(true).PromptForMultipleSelection()
}
