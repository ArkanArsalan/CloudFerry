// Package onedrive holds OneDrive-specific provider behaviour: the browser sign-in and the names OneDrive cannot store. It must not know about the syncer (scheduling, pair state) or operating system integration, and it reaches the cloud only through the Engine interface.
package onedrive
