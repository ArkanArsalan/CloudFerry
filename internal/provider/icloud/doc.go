// Package icloud holds iCloud-specific provider behaviour, mainly authentication and its quirks. It must not know about the syncer (scheduling, pair state) or operating system integration, and it reaches the cloud only through the Engine interface.
package icloud
