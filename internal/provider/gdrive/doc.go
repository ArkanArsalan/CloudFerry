// Package gdrive holds Google Drive-specific provider behaviour: the browser sign-in and the bin. It must not know about the syncer (scheduling, pair state) or operating system integration, and it reaches the cloud only through the Engine interface.
package gdrive
